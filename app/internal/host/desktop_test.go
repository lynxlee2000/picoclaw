//go:build !ios && !android

package host

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestDesktopHostTrayDecoupledFromGatewayLock(t *testing.T) {
	h := New(nil).(*desktopHost)
	defer func() {
		_ = h.Shutdown(context.Background())
	}()

	// Hold h.mu to simulate an in-progress ConnectLocal startup/probe.
	h.mu.Lock()
	defer h.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if h.TrayAvailable() {
			t.Error("expected TrayAvailable false before tray initialization")
		}
		h.SetCloseToTray(true)
		h.trayMu.Lock()
		if h.closeToTray {
			t.Error("closeToTray should stay false when trayReady is false")
		}
		h.trayReady = true
		h.trayMu.Unlock()

		if !h.TrayAvailable() {
			t.Error("expected TrayAvailable true after trayReady")
		}
		h.SetCloseToTray(true)
		h.trayMu.Lock()
		got := h.closeToTray
		h.trayMu.Unlock()
		if !got {
			t.Error("expected closeToTray true when trayReady is true")
		}
		h.SetCloseToTray(false)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tray operations blocked on gateway lifecycle lock h.mu")
	}
}

func TestDesktopHostShutdownAndCanceledConnect(t *testing.T) {
	h := New(nil).(*desktopHost)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.ConnectLocal(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if err := h.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, err := h.ConnectLocal(context.Background(), ""); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("expected net.ErrClosed after Shutdown, got %v", err)
	}
	h.mu.Lock()
	inst := h.instance
	h.mu.Unlock()
	if inst != nil {
		t.Fatal("expected h.instance to be nil after Shutdown")
	}
}
