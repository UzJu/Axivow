package httptransport

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDispositionRequiresValidStateAndReason(t *testing.T) {
	s := &server{}
	for _, body := range []string{`{"state":"unknown"}`, `{"state":"false_positive"}`, `{"state":"accepted_risk","comment":"  "}`, `{"state":"remediation_requested","comment":"please repair"}`} {
		w := httptest.NewRecorder()
		s.handleTriageFinding(w, httptest.NewRequest("PATCH", "/api/v1/findings/example", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid disposition reached storage: %d", w.Code)
		}
	}
}
