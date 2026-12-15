//go:build !darwin && !linux && !windows

package local

import "errors"

func freeSpace(string) (int64, error) { return 0, errors.ErrUnsupported }
