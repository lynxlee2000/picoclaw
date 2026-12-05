# PicoBot

PicoBot is the MyGo client for PicoClaw Gateway. On a desktop, choose **Use this computer** to attach to a running local Gateway or start one. Add remote Gateways by URL and device token, or generate a pairing code from an existing connection and redeem it on another device.

## Run on a desktop

```sh
cd app
GOFLAGS=-tags=goolm go tool mygo dev
```

Use **Settings → Models** to configure a default model on a new Gateway. **Activity** shows events and pending approvals across connected Gateways. **Explore** opens scheduled tasks, skills, evolution drafts, and channels.

## Connect to a remote Gateway

Start a current PicoClaw build with the control plane enabled. Enable the Pico channel for chat. The Gateway defaults to a loopback listener. A phone needs a reachable LAN address or an HTTPS endpoint. Use HTTPS when connecting over a network you do not trust.

An existing Pico token can authenticate during migration. A Gateway without one issues a bootstrap token at startup when no active device token exists. Create a pairing ticket, scan it on the phone, and revoke the bootstrap device after enrollment. Disabling the control plane or changing its authentication and event limits requires a Gateway restart.

## Build and verify

```sh
cd app
go test -race -tags goolm ./...
GOFLAGS=-tags=goolm go tool mygo vet .
GOFLAGS=-tags=goolm go tool mygo build -platform darwin/universal,windows/amd64
go tool mygo doctor
```

Desktop builds are written under `dist/`. Windows installers require NSIS. Mobile packages require the Android SDK and NDK or Xcode and iOS provisioning. The mobile client connects to an existing Gateway.
