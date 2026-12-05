package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// modelAddressEndpointEvidence is one terminal's egress state for the
// requested authority, enriched with endpoint inventory metadata.
type modelAddressEndpointEvidence struct {
	inventory.ModelEgressRecord
	EndpointHostname string     `json:"endpoint_hostname"`
	EndpointOS       string     `json:"endpoint_os"`
	EndpointStatus   string     `json:"endpoint_status"`
	InstallationID   string     `json:"installation_id"`
	AgentVersion     string     `json:"agent_version"`
	LastSeenAt       *time.Time `json:"last_seen_at,omitempty"`
}

// modelAddressEvidence is one page of terminals plus whole-authority
// aggregates. EndpointCount is the terminal total, never the page size.
type modelAddressEvidence struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Page  int    `json:"page"`
	Limit int    `json:"limit"`
	inventory.ModelEgressAuthorityAggregate
	Items []modelAddressEndpointEvidence `json:"items"`
}

// handleListModelAddressEvidence returns one page of per-terminal egress
// evidence for one host:port and whole-authority aggregates, so the console can
// show the terminal total, the loaded range, and the state distribution without
// treating a page as the full set.
func (s *server) handleListModelAddressEvidence(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("host"))), ".")
	if host == "" || strings.ContainsAny(host, " /\\?#@") {
		writeError(w, r, http.StatusBadRequest, "invalid_host", "host 必须是 host:port 中的主机名")
		return
	}
	port, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
	if err != nil || port < 1 || port > 65535 {
		writeError(w, r, http.StatusBadRequest, "invalid_port", "port 必须是 1–65535 之间的整数")
		return
	}
	if s.modelEgress == nil {
		writeError(w, r, http.StatusServiceUnavailable, "egress_unavailable", "模型出口状态存储未启用")
		return
	}
	page := parsePage(r)
	limit := parseLimit(r)
	offset := (page - 1) * limit
	records, aggregate, err := s.modelEgress.PageModelEgressByAuthority(
		r.Context(), p.User.OrganizationID, host, port, offset, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址终端证据失败")
		return
	}

	endpointIDs := make(map[string]struct{}, len(records))
	for _, record := range records {
		endpointIDs[record.EndpointID] = struct{}{}
	}
	items := make([]modelAddressEndpointEvidence, 0, len(records))
	endpoints := make(map[string]inventory.Endpoint, len(endpointIDs))
	for _, record := range records {
		item := modelAddressEndpointEvidence{ModelEgressRecord: record}
		if s.inventory != nil {
			endpoint, seen := endpoints[record.EndpointID]
			if !seen {
				endpoint, err = s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, record.EndpointID)
				if err != nil && !errors.Is(err, inventory.ErrNotFound) {
					writeError(w, r, http.StatusInternalServerError, "internal_error", "查询终端信息失败")
					return
				}
				endpoints[record.EndpointID] = endpoint
			}
			if endpoint.ID != "" {
				item.EndpointHostname = endpoint.Hostname
				item.EndpointOS = endpoint.OS
				item.EndpointStatus = string(endpoint.Status)
				item.InstallationID = endpoint.InstallationID
				item.AgentVersion = endpoint.AgentVersion
				item.LastSeenAt = endpoint.LastSeenAt
			}
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, modelAddressEvidence{
		Host:                          host,
		Port:                          port,
		Page:                          page,
		Limit:                         limit,
		ModelEgressAuthorityAggregate: aggregate,
		Items:                         items,
	})
}
