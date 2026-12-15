//go:build !cgo

package voice

import (
	"context"
	"errors"
)

const Available = false

func Record(context.Context, <-chan struct{}, func()) ([]byte, error) {
	return nil, errors.ErrUnsupported
}
