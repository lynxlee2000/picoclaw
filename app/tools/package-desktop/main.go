// Command package-desktop builds a single-platform PicoBot installer. The native
// speech engine is verified before it enters MyGo's normal signing pipeline.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sipeed/picoclaw/pkg/audio/asr/local"
)

func main() {
	target := flag.String("platform", runtime.GOOS+"/"+runtime.GOARCH, "GOOS/GOARCH to package. Pass MyGo build flags after --")
	flag.Parse()
	if err := build(*target, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build(platform string, flags []string) error {
	if _, err := os.Stat("mygo.json"); err != nil {
		return fmt.Errorf("run package-desktop from app: %w", err)
	}
	for _, arg := range flags {
		if strings.HasPrefix(strings.TrimLeft(arg, "-"), "platform") {
			return fmt.Errorf("pass one -platform before --")
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	resources := filepath.Join("resources", strings.ReplaceAll(platform, "/", "-"))
	fmt.Println("Preparing transcribe.cpp for", platform)
	dir, err := local.StageRuntime(ctx, platform, resources)
	if err != nil {
		return fmt.Errorf("prepare speech runtime: %w", err)
	}
	defer os.RemoveAll(dir)
	args := append([]string{"tool", "mygo", "build", "-platform", platform}, flags...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=1", "GOFLAGS=-tags=goolm,picobot_bundle")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
