//go:build unix

package config

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockConfigFile(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }
