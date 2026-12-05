//go:build ios || android

package host

import (
	"context"
	"errors"
	"log"
	"net/url"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/plugins/push"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
)

type mobileHost struct{}

func New(_ []byte) Host { return mobileHost{} }

func (mobileHost) LocalAvailable() bool             { return false }
func (mobileHost) Shutdown(context.Context) error   { return nil }
func (mobileHost) OpenAtLogin() bool                { return false }
func (mobileHost) SetOpenAtLogin(bool) error        { return errors.ErrUnsupported }
func (mobileHost) HapticSelection()                 { mygo.Haptics.Selection() }
func (mobileHost) HapticSuccess()                   { mygo.Haptics.Success() }
func (mobileHost) ShareText(text string) error      { return mygo.Share(mygo.ShareOptions{Text: text}) }
func (mobileHost) OpenExternal(rawURL string) error { return mygo.Shell.OpenExternal(rawURL) }

func (mobileHost) ConnectLocal(context.Context, string) (*client.GatewayClient, error) {
	return nil, errors.ErrUnsupported
}

func (mobileHost) PickAttachment(ctx context.Context, _ *mygo.Window) ([]string, error) {
	return imagepicker.Pick(ctx, imagepicker.Options{Kind: imagepicker.Images, Limit: 1})
}

func (mobileHost) SaveMediaCopy(data []byte, filename string) error {
	return saveMediaCopy(data, filename)
}
func (mobileHost) NotifyApproval(string, string, *mygo.Window) {}
func (mobileHost) IntegrateDesktop(*mygo.Window, func(), func(), func(string), func()) {
}

type qrScanner struct {
	camera *camera.Camera
	once   sync.Once
}

func (s *qrScanner) Preview() ui.NativeWebView { return s.camera }

func (s *qrScanner) Close() { s.once.Do(s.camera.Destroy) }

func (mobileHost) StartQRScanner(win *mygo.Window, onPairLink func(string)) (QRScanner, error) {
	scanner := &qrScanner{}
	cam, err := camera.New(win, camera.Options{OnCode: func(code camera.Code) {
		link, err := url.Parse(code.Text)
		if err != nil || link.Scheme != "picobot" || link.Host != "pair" || link.RawQuery == "" || scanner.camera == nil {
			return
		}
		scanner.once.Do(func() {
			scanner.camera.Destroy()
			if onPairLink != nil {
				onPairLink(code.Text)
			}
		})
	}})
	if err != nil {
		return nil, err
	}
	scanner.camera = cam
	return scanner, nil
}

func (mobileHost) RegisterPushToken(ctx context.Context, register func(provider, token string) error) {
	if register == nil || ctx.Err() != nil {
		return
	}
	go func() {
		updates := make(chan string, 1)
		off := push.OnToken(func(token string) {
			select {
			case <-updates:
			default:
			}
			updates <- token
		})
		defer off()

		token, err := push.Register(ctx)
		if err != nil {
			var native *mygo.NativeError
			unconfigured := errors.As(err, &native) &&
				(native.Code == "NoFirebase" || strings.Contains(native.Message, "aps-environment"))
			if ctx.Err() == nil && !errors.Is(err, errors.ErrUnsupported) && !unconfigured {
				log.Printf("PicoBot push registration: %v", err)
			}
			return
		}
		provider := "apns"
		if runtime.GOOS == "android" {
			provider = "fcm"
		}
		var registered string
		for ctx.Err() == nil {
			if token != "" && token != registered {
				if err := register(provider, token); err == nil {
					registered = token
				} else {
					log.Printf("PicoBot could not register its %s push token with the Gateway", provider)
				}
			}
			select {
			case <-ctx.Done():
				return
			case token = <-updates:
			}
		}
	}()
}
