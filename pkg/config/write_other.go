//go:build !unix && !windows

package config

import "os"

func lockConfigFile(*os.File) error { return os.ErrInvalid }
