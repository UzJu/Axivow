package httptransport

import (
	"encoding/json"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type sandboxEgressPolicyBody struct {
	Name  string                `json:"name"`
	Rules []protocol.EgressRule `json:"rules"`
}

func (s *server) handleListSandboxEgressPolicies(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	items, err := s.sandboxes.ListEgressPolicies(r.Context(), p.User.OrganizationID)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, emptyIfNil(items))
}

func (s *server) handleCreateSandboxEgressPolicy(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var body sandboxEgressPolicyBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体无效")
		return
	}
	if err := protocol.ValidateEgressPolicy(protocol.EgressPolicy{Name: body.Name, Rules: body.Rules}); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	item, err := s.sandboxes.CreateEgressPolicy(r.Context(), p.User.OrganizationID, body.Name, body.Rules)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *server) handleUpdateSandboxEgressPolicy(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var body sandboxEgressPolicyBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体无效")
		return
	}
	if err := protocol.ValidateEgressPolicy(protocol.EgressPolicy{Name: body.Name, Rules: body.Rules}); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	item, err := s.sandboxes.UpdateEgressPolicy(r.Context(), p.User.OrganizationID, r.PathValue("id"), body.Name, body.Rules)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) handleDeleteSandboxEgressPolicy(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	if err := s.sandboxes.DeleteEgressPolicy(r.Context(), p.User.OrganizationID, r.PathValue("id")); err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
