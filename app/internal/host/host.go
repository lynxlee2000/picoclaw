package host

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
)

type LocalConnection struct {
	Endpoint string
	Token    string
}

type QRScanner interface {
	Preview() ui.NativeWebView
	Close()
}

type Host interface {
	LocalAvailable() bool
	HasConfiguredLocalModel() bool
	ConnectLocal(ctx context.Context, savedLocalToken string) (*client.GatewayClient, error)
	Shutdown(ctx context.Context) error
	OpenExternal(rawURL string) error
	IntegrateDesktop(win *mygo.Window, onShow func(), onOpenActivity func(), onFileDrop func(path string), onBeforeQuit func())
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
	HapticSelection()
	HapticSuccess()
	StartQRScanner(win *mygo.Window, onPairLink func(string)) (QRScanner, error)
}
