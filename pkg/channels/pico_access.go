package channels

import "net/http"

// PicoAccess authorizes native chat and media requests. Attach rechecks device
// validity after upgrade and ties the socket lifetime to device revocation.
type PicoAccess func(r *http.Request, legacyToken string, allowQuery bool) (subprotocol string, attach func(func()) (func(), bool), ok bool)

func WithPicoAccess(access PicoAccess) ManagerOption {
	return func(m *Manager) { m.picoAccess = access }
}

// MountHTTP registers a shared endpoint after SetupHTTPServerListeners.
func (m *Manager) MountHTTP(path string, handler http.Handler) {
	m.mux.Handle(path, handler)
}
