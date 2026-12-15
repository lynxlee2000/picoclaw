//go:build !((!ios && !android && (darwin || (linux && (cgo || asr_native))) && (arm64 || amd64)) || (windows && amd64))

package local

import (
	"context"
	"errors"
)

// A static Linux build must still run on systems without the glibc
// dynamic loader (including the project's Alpine containers).
const nativeEnabled = false

func openNative(context.Context, *storage, Options) (engine, error) {
	return nil, errors.ErrUnsupported
}
