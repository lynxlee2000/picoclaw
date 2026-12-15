package channels

import "net/http"

// PicoAccess authorizes native chat and media requests. Attach rechecks device
// validity after upgrade and ties the socket lifetime to device revocation.
type PicoAccess func(r *http.Request, legacyToken string, allowQuery bool) (subprotocol string, attach func(func()) (func(), bool), ok bool)

func WithPicoAccess(access PicoAccess) ManagerOption {
	return func(m *Manager) { m.picoAccess = access }
}

func (m *Manager) configureChannel(ch Channel) {
	if setter, ok := ch.(interface{ SetPicoAccess(access PicoAccess) }); ok && m.picoAccess != nil {
		setter.SetPicoAccess(m.picoAccess)
	}
	if setter, ok := ch.(RequestLookupSetter); ok && m.requestLookup != nil {
		setter.SetRequestLookup(m.requestLookup)
	}
	if setter, ok := ch.(SessionViewSetter); ok && m.sessionView != nil {
		setter.SetSessionView(m.sessionView)
	}
}

// MountHTTP registers a shared endpoint after SetupHTTPServerListeners.
func (m *Manager) MountHTTP(path string, handler http.Handler) {
	m.mux.Handle(path, handler)
}
