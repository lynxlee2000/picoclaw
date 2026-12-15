//go:build !cgo

package voice

import (
	"context"
	"errors"
)

const Available = false

func Record(context.Context, <-chan struct{}, func(), func(float32)) ([]byte, error) {
	return nil, errors.ErrUnsupported
}
