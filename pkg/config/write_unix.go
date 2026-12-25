//go:build unix

package config

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func lockConfigFile(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }

func lockConfigFileShared(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_SH) }

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Sync(); err != nil &&
		!errors.Is(err, unix.EINVAL) &&
		!errors.Is(err, unix.EROFS) &&
		!errors.Is(err, unix.EBADF) &&
		!errors.Is(err, unix.EOPNOTSUPP) &&
		!errors.Is(err, unix.ENOTSUP) {
		return err
	}
	return nil
}
