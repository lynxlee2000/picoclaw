//go:build !ios && !android

package host

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/pid"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type desktopHost struct {
	mu       sync.Mutex
	instance *gateway.Runtime
	ctx      context.Context
	stop     context.CancelFunc
	trayIcon []byte

	trayMu      sync.Mutex
	trayReady   bool
	closeToTray bool
}

func New(icon []byte) Host {
	ctx, stop := context.WithCancel(context.Background())
	return &desktopHost{ctx: ctx, stop: stop, trayIcon: icon}
}

func (*desktopHost) LocalAvailable() bool { return true }

func (*desktopHost) HasConfiguredLocalModel() bool {
	configPath := os.Getenv(config.EnvConfig)
	if configPath == "" {
		configPath = filepath.Join(config.GetHome(), "config.json")
	}
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		return false
	}
	return cfg.HasRegistry() && providers.Eligible(cfg, cfg.Agents.Defaults.ModelName, config.PurposeChat)
}

func (h *desktopHost) ConnectLocal(ctx context.Context, savedLocalToken string) (*client.GatewayClient, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancelConnect := context.WithCancel(ctx)
	defer cancelConnect()
	stopConnect := context.AfterFunc(h.ctx, cancelConnect)
	defer stopConnect()
	home := config.GetHome()
	if data := pid.ReadPidFileWithCheck(home); data != nil {
		return attachLocal(ctx, data, savedLocalToken)
	}

	configPath := os.Getenv(config.EnvConfig)
	if configPath == "" {
		configPath = filepath.Join(home, "config.json")
	}
	if _, err := os.Stat(configPath); errors.Is(err, os.ErrNotExist) {
		cfg := config.DefaultConfig()
		cfg.Agents.Defaults.Workspace = filepath.Join(home, "workspace")
		if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
			return nil, err
		}
		if err := config.SaveConfig(configPath, cfg); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	if prev := h.instance; prev != nil {
		h.instance = nil
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = prev.Stop(stopCtx)
		stopCancel()
	}

	instance := &gateway.Runtime{
		Home: home, ConfigPath: configPath, AllowEmpty: true, EnablePico: true, Embedded: true,
		SuppressBootstrapToken: true, RegisterControlPlane: controlapi.Register,
	}
	// The startup action can cancel initialization. Once ready, the
	// runtime stays alive until the host shuts down.
	runCtx, cancelRun := context.WithCancel(h.ctx)
	stopStartup := context.AfterFunc(ctx, cancelRun)
	err := instance.Start(runCtx)
	stopStartup()
	if err != nil {
		cancelRun()
		if ctx.Err() == nil {
			if data := pid.ReadPidFileWithCheck(home); data != nil && data.PID != os.Getpid() {
				return attachLocal(ctx, data, savedLocalToken)
			}
		}
		return nil, err
	}
	rollback := func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = instance.Stop(stopCtx)
		cancelRun()
	}
	data := pid.ReadPidFileWithCheck(home)
	if data == nil {
		rollback()
		return nil, errors.New("embedded Gateway did not publish its local address")
	}
	c, err := attachLocal(ctx, data, savedLocalToken)
	if err != nil {
		rollback()
		return nil, err
	}
	if h.ctx.Err() != nil {
		rollback()
		return nil, net.ErrClosed
	}
	h.instance = instance
	go func() {
		defer cancelRun()
		_ = instance.Wait()
		h.mu.Lock()
		if h.instance == instance {
			h.instance = nil
		}
		h.mu.Unlock()
	}()
	return c, nil
}

func attachLocal(ctx context.Context, data *pid.PidFileData, savedLocalToken string) (*client.GatewayClient, error) {
	host := strings.Trim(data.Host, "[]")
	addr, _ := netip.ParseAddr(host)
	loopback := strings.EqualFold(host, "localhost") || addr.Unmap().IsLoopback()
	probe := func(host, token string) (*client.GatewayClient, error) {
		target := LocalConnection{Endpoint: "http://" + net.JoinHostPort(host, strconv.Itoa(data.Port)), Token: token}
		c, err := client.New(target.Endpoint, target.Token)
		if err != nil {
			return nil, err
		}
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_, err = c.Info(probeCtx)
		return c, err
	}
	probeHost := "127.0.0.1"
	if loopback {
		probeHost = host
	}
	c, err := probe(probeHost, data.Token)
	if err == nil {
		return c, nil
	}
	if loopback || !isLocalAddress(addr) {
		return nil, fmt.Errorf("connect to the local Gateway on %s: %w", probeHost, err)
	}
	if savedLocalToken == "" {
		return nil, fmt.Errorf("the Gateway at %s is unavailable over loopback and requires a saved credential: %w", host, err)
	}
	c, err = probe(host, savedLocalToken)
	if err != nil {
		return nil, fmt.Errorf("connect to the local Gateway at %s with the saved credential: %w", host, err)
	}
	return c, nil
}

func isLocalAddress(addr netip.Addr) bool {
	if !addr.IsValid() || addr.IsUnspecified() {
		return false
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addresses {
		prefix, err := netip.ParsePrefix(a.String())
		if err == nil && prefix.Addr().Unmap() == addr.WithZone("").Unmap() {
			return true
		}
	}
	return false
}

func (h *desktopHost) Shutdown(ctx context.Context) error {
	h.stop()
	h.mu.Lock()
	instance := h.instance
	h.mu.Unlock()
	if instance == nil {
		return nil
	}
	err := instance.Stop(ctx)
	h.mu.Lock()
	if h.instance == instance {
		h.instance = nil
	}
	h.mu.Unlock()
	return err
}

func (*desktopHost) OpenExternal(rawURL string) error { return mygo.Shell.OpenExternal(rawURL) }

func (h *desktopHost) IntegrateDesktop(win *mygo.Window, onShow, onOpenActivity func(), onFileDrop func(string), onBeforeQuit func()) {
	show := func() {
		win.Show()
		if onShow != nil {
			onShow()
		}
	}
	mygo.App.OnNotificationClick(func(string) {
		show()
		if onOpenActivity != nil {
			onOpenActivity()
		}
	})
	if onFileDrop != nil {
		win.OnFileDrop(func(event *mygo.FileDropEvent) {
			for _, path := range event.Paths {
				onFileDrop(path)
			}
		})
	}

	quitting := false
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting = true
		if onBeforeQuit != nil {
			onBeforeQuit()
		}
	})
	mygo.App.OnQuitCanceled(func() { quitting = false })

	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "picobot", Icon: h.trayIcon, ToolTip: "PicoBot"})
	if err != nil {
		return
	}
	h.trayMu.Lock()
	h.trayReady = true
	h.trayMu.Unlock()
	updateMenu := func(string) {
		tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Label: locales.OpenApp(), Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			{Role: mygo.RoleQuit},
		}))
	}
	updateMenu("")
	removeListener := mygo.App.OnLocaleChanged(updateMenu)
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { removeListener() })
	win.OnClose(func(event *mygo.CloseEvent) {
		h.trayMu.Lock()
		minimize := h.closeToTray
		h.trayMu.Unlock()
		if !quitting && minimize {
			event.PreventDefault()
			win.Hide()
		}
	})
	release := mygo.Power.KeepRunning("Keep the personal Gateway available")
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { release(); tray.Destroy() })
}

func (*desktopHost) OpenAtLogin() bool                { return mygo.App.OpenAtLogin() }
func (*desktopHost) SetOpenAtLogin(enable bool) error { return mygo.App.SetOpenAtLogin(enable) }
func (*desktopHost) HapticSelection()                 {}
func (*desktopHost) HapticSuccess()                   {}
func (*desktopHost) StartQRScanner(*mygo.Window, func(string)) (QRScanner, error) {
	return nil, errors.ErrUnsupported
}

func (h *desktopHost) TrayAvailable() bool {
	h.trayMu.Lock()
	defer h.trayMu.Unlock()
	return h.trayReady
}
func (h *desktopHost) SetCloseToTray(on bool) {
	h.trayMu.Lock()
	defer h.trayMu.Unlock()
	h.closeToTray = on && h.trayReady
}
