//go:build !unix && !windows

package config

import "os"

func lockConfigFile(*os.File) error { return os.ErrInvalid }

func lockConfigFileShared(*os.File) error { return os.ErrInvalid }

func syncDir(string) error { return nil }
