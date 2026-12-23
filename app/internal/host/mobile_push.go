//go:build android || (ios && !picobot_personal)

package host

import (
	"context"
	"errors"
	"log"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/push"
)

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
