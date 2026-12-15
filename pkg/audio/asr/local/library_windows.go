//go:build amd64

package local

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func loadLibrary(path string, store *storage) (uintptr, error) {
	// Load in dependency order before transcribe.dll, even for a read-only
	// installation. Never change the process-wide DLL search directory.
	archive := store.path(windowsCRT)
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(archive), "msvc-"+windowsCRT.Revision))
	if err != nil {
		return 0, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	if err = stageCRT(archive, dir, windowsCRT); err != nil {
		return 0, err
	}
	loadedCRTs := make([]windows.Handle, 0, len(crtFiles))
	freeCRTs := func() {
		for i := len(loadedCRTs) - 1; i >= 0; i-- {
			_ = windows.FreeLibrary(loadedCRTs[i])
		}
	}
	for _, name := range crtFiles {
		h, loadErr := windows.LoadLibraryEx(
			filepath.Join(dir, name),
			0,
			windows.LOAD_LIBRARY_SEARCH_SYSTEM32,
		)
		if loadErr != nil {
			freeCRTs()
			return 0, loadErr
		}
		loadedCRTs = append(loadedCRTs, h)
	}
	h, err := windows.LoadLibraryEx(
		path,
		0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32,
	)
	if err != nil {
		freeCRTs()
		return 0, err
	}
	return uintptr(h), nil
}

func symbol(handle uintptr, name string) (uintptr, error) {
	return windows.GetProcAddress(windows.Handle(handle), name)
}

func closeLibrary(handle uintptr) {
	if handle != 0 {
		_ = windows.FreeLibrary(windows.Handle(handle))
	}
}
