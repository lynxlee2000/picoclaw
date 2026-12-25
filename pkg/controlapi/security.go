package controlapi

import (
	"net/http"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *server) mountSecurityPolicy(mux *http.ServeMux) {
	mux.HandleFunc("GET "+protocol.SecurityPolicyRoute, s.getSecurityPolicy)
	mux.HandleFunc("PUT "+protocol.SecurityPolicyRoute, s.putSecurityPolicy)
}

func (s *server) getSecurityPolicy(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	respond(w, http.StatusOK, protocol.SecurityPolicyState{
		Policy:              cfg.EffectiveSecurityPolicy(),
		RestrictToWorkspace: cfg.Agents.Defaults.RestrictToWorkspace,
		CanManage:           hasScope(principalFrom(r).Device, "admin"),
	})
}

func (s *server) putSecurityPolicy(w http.ResponseWriter, r *http.Request) {
	var input protocol.SecurityPolicyInput
	if !readRegistryJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.Policy) == "" {
		s.problemDetail(w, http.StatusBadRequest, "invalid_security_policy", "security policy is required")
		return
	}
	policy, err := config.ParseSecurityPolicy(input.Policy)
	if err != nil {
		s.problemDetail(w, http.StatusBadRequest, "invalid_security_policy", err.Error())
		return
	}
	s.applyConfig(w, r, func(cfg *config.Config) error {
		return cfg.ApplySecurityPolicy(policy)
	})
}
