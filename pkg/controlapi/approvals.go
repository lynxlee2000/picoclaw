package controlapi

import "net/http"

func (s *server) mountApprovals(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/approvals", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, s.options.Agent.ListPendingApprovals())
	})
	mux.HandleFunc("POST /v1/approvals/{token}/resolve", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Approve *bool `json:"approve"`
		}
		if !readJSON(w, r, &request) {
			return
		}
		if request.Approve == nil {
			problem(w, http.StatusBadRequest, "approve_required")
			return
		}
		d := principalFrom(r).Device
		if !s.options.Agent.ResolveExecApproval(r.PathValue("token"), *request.Approve, d.Principal) {
			problem(w, http.StatusConflict, "approval_not_pending")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
