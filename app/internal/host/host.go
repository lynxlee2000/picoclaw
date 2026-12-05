package host

import (
	"context"
	"os"
	"path/filepath"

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
	ConnectLocal(ctx context.Context, savedLocalToken string) (*client.GatewayClient, error)
	Shutdown(ctx context.Context) error
	PickAttachment(ctx context.Context, win *mygo.Window) ([]string, error)
	SaveMediaCopy(data []byte, filename string) error
	OpenExternal(rawURL string) error
	NotifyApproval(gatewayName, eventID string, win *mygo.Window)
	IntegrateDesktop(win *mygo.Window, onShow func(), onOpenActivity func(), onFileDrop func(path string), onBeforeQuit func())
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
	HapticSelection()
	HapticSuccess()
	ShareText(text string) error
	StartQRScanner(win *mygo.Window, onPairLink func(string)) (QRScanner, error)
	RegisterPushToken(ctx context.Context, register func(provider, token string) error)
}

func saveMediaCopy(data []byte, filename string) error {
	f, err := os.CreateTemp("", "picobot-media-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	filename = filepath.Base(filename)
	if filename == "." || filename == ".." || filename == string(os.PathSeparator) {
		filename = "attachment"
	}
	_, err = mygo.Dialog.SaveCopy(f.Name(), filename)
	return err
}
