package admin

import (
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
)

// Virtual key listing pagination. The console requests 20 rows per page; the
// upper bound keeps a single response small enough for the control plane.
const (
	defaultKeyPageSize = 20
	maxKeyPageSize     = 200
)

var (
	errInvalidKeyPage     = errors.New("invalid_page")
	errInvalidKeyPageSize = errors.New("invalid_page_size")
	errInvalidKeyStatus   = errors.New("invalid_status")
)

// KeyListFilter narrows a virtual key listing. Empty fields leave that
// dimension unfiltered. Status is one of enabled, disabled or expired and
// follows the console definition: disabled takes precedence over expiry.
type KeyListFilter struct {
	Query  string
	Group  string
	Status string
}

// keyPageJSON is the GET /api/v1/gateway/keys response envelope. Items keep the
// redacted key shape (SecretHash has no JSON form).
type keyPageJSON struct {
	Items    []policy.Key `json:"items"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}

// serveKeyList answers the paginated key listing with server-side q/group/status
// filtering. The in-memory fallback (no PostgreSQL configured) applies the same
// semantics so console behavior does not depend on the storage adapter.
func (s *Store) serveKeyList(w http.ResponseWriter, r *http.Request) {
	filter, page, pageSize, err := parseKeyListQuery(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if s.pg != nil {
		keys, total, err := s.pg.ListKeysPage(r.Context(), filter, page, pageSize)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, keyPageJSON{Items: keys, Total: total, Page: page, PageSize: pageSize})
		return
	}
	s.mu.RLock()
	keys := make([]policy.Key, 0, len(s.keys))
	for _, k := range s.keys {
		keys = append(keys, k)
	}
	s.mu.RUnlock()
	sort.Slice(keys, func(i, j int) bool { return keys[i].KeyID < keys[j].KeyID })
	items, total := filterKeyPage(keys, filter, page, pageSize)
	writeJSON(w, http.StatusOK, keyPageJSON{Items: items, Total: total, Page: page, PageSize: pageSize})
}

func parseKeyListQuery(values url.Values) (KeyListFilter, int, int, error) {
	filter := KeyListFilter{
		Query:  strings.TrimSpace(values.Get("q")),
		Group:  strings.TrimSpace(values.Get("group")),
		Status: strings.TrimSpace(values.Get("status")),
	}
	switch filter.Status {
	case "", "enabled", "disabled", "expired":
	default:
		return KeyListFilter{}, 0, 0, errInvalidKeyStatus
	}
	page, err := parseKeyPage(values.Get("page"))
	if err != nil {
		return KeyListFilter{}, 0, 0, err
	}
	pageSize, err := parseKeyPageSize(values.Get("page_size"))
	if err != nil {
		return KeyListFilter{}, 0, 0, err
	}
	return filter, page, pageSize, nil
}

func parseKeyPage(raw string) (int, error) {
	if raw == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, errInvalidKeyPage
	}
	return n, nil
}

func parseKeyPageSize(raw string) (int, error) {
	if raw == "" {
		return defaultKeyPageSize, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, errInvalidKeyPageSize
	}
	if n > maxKeyPageSize {
		n = maxKeyPageSize
	}
	return n, nil
}

// filterKeyPage applies KeyListFilter to sorted keys and returns one page plus
// the total number of matching keys.
func filterKeyPage(keys []policy.Key, f KeyListFilter, page, pageSize int) ([]policy.Key, int) {
	q := strings.ToLower(f.Query)
	now := time.Now()
	matched := make([]policy.Key, 0, len(keys))
	for _, k := range keys {
		if f.Group != "" && k.Group != f.Group {
			continue
		}
		if f.Status != "" && keyListStatus(k, now) != f.Status {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(k.KeyID), q) &&
			!strings.Contains(strings.ToLower(k.AppID), q) &&
			!strings.Contains(strings.ToLower(k.Name), q) {
			continue
		}
		matched = append(matched, k)
	}
	total := len(matched)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return matched[start:end], total
}

// keyListStatus mirrors the console status labels: a disabled key is reported
// as disabled even when it has also expired.
func keyListStatus(k policy.Key, now time.Time) string {
	if k.Disabled {
		return "disabled"
	}
	if !k.ExpiresAt.IsZero() && !k.ExpiresAt.After(now) {
		return "expired"
	}
	return "enabled"
}
