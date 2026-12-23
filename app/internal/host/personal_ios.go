//go:build ios && picobot_personal

package host

import "context"

// Personal Team profiles lack the APNs entitlement required by the push plugin.
func (mobileHost) RegisterPushToken(context.Context, func(string, string) error) {}
