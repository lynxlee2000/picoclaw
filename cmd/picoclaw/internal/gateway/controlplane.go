//go:build !no_controlapi

package gateway

import "github.com/sipeed/picoclaw/pkg/controlapi"

var registerControlPlane = controlapi.Register
