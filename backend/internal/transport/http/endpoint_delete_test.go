package httptransport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeDeleteEndpointStore records DeleteEndpoint calls and returns the
// configured error through the embedded nil inventory.Store.
type fakeDeleteEndpointStore struct {
	inventory.Store
	calls []string
	err   error
}

func (s *fakeDeleteEndpointStore) DeleteEndpoint(_ context.Context, orgID, endpointID string) error {
	s.calls = append(s.calls, orgID+"/"+endpointID)
	return s.err
}

func deleteEndpointRequest(endpointID, body string) *http.Request {
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/endpoints/"+endpointID, strings.NewReader(body))
	req.SetPathValue("id", endpointID)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1"}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func TestDeleteEndpointDeletesInOrganization(t *testing.T) {
	store := &fakeDeleteEndpointStore{}
	s := &server{inventory: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleDeleteEndpoint(rec, deleteEndpointRequest("ep-1", `{"reason":"测试机下线"}`))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(store.calls) != 1 || store.calls[0] != "org-1/ep-1" {
		t.Fatalf("calls = %v", store.calls)
	}
}

func TestDeleteEndpointAcceptsEmptyBody(t *testing.T) {
	store := &fakeDeleteEndpointStore{}
	s := &server{inventory: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleDeleteEndpoint(rec, deleteEndpointRequest("ep-1", ""))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteEndpointRejectsActiveEndpoint(t *testing.T) {
	store := &fakeDeleteEndpointStore{err: inventory.ErrEndpointNotDeletable}
	s := &server{inventory: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleDeleteEndpoint(rec, deleteEndpointRequest("ep-1", `{}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "endpoint_not_deletable" {
		t.Fatalf("code = %q", code)
	}
}

func TestDeleteEndpointNotFound(t *testing.T) {
	store := &fakeDeleteEndpointStore{err: inventory.ErrNotFound}
	s := &server{inventory: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleDeleteEndpoint(rec, deleteEndpointRequest("ep-missing", `{}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteEndpointRejectsInvalidJSON(t *testing.T) {
	store := &fakeDeleteEndpointStore{}
	s := &server{inventory: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleDeleteEndpoint(rec, deleteEndpointRequest("ep-1", `{"reason":`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(store.calls) != 0 {
		t.Fatalf("invalid body must not reach the store, calls = %v", store.calls)
	}
}
