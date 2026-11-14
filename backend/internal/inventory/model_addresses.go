package inventory

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ModelAddressEntry is one model address (host:port) aggregated across every
// model identity that reported it, with the latest egress evidence.
type ModelAddressEntry struct {
	// Address is one canonical URL that produced this host:port.
	Address      string               `json:"address"`
	Host         string               `json:"host"`
	Port         int                  `json:"port"`
	AddressClass EndpointAddressClass `json:"address_class"`
	Products     []string             `json:"products"`
	// Models is a bounded sample of model identities using the address.
	Models     []string            `json:"models"`
	ModelCount int                 `json:"model_count"`
	Egress     *ModelAddressEgress `json:"egress,omitempty"`
}

// ModelAddressEgress counts the latest egress rows behind one address. A row
// is "blocked" only when the agent reported an applied or partial layer; an
// expected block without evidence stays "unenforced". These are evidence
// counts, not a security verdict.
type ModelAddressEgress struct {
	EndpointCount int `json:"endpoint_count"`
	Blocked       int `json:"blocked"`
	Unenforced    int `json:"unenforced"`
	Observe       int `json:"observe"`
	Allowed       int `json:"allowed"`
	Withheld      int `json:"withheld"`
	// Expectation is the most restrictive expectation across endpoints.
	Expectation   string     `json:"expectation"`
	AppliedLayers []string   `json:"applied_layers"`
	ObservedState string     `json:"observed_state"`
	ObservedAt    *time.Time `json:"observed_at,omitempty"`
}

// ModelAddressList is one page of the console address inventory. Addresses can
// number in the thousands, so the API pages and filters server-side and joins
// egress evidence only for the returned rows.
type ModelAddressList struct {
	Items         []ModelAddressEntry `json:"items"`
	Total         int                 `json:"total"`
	Page          int                 `json:"page"`
	Limit         int                 `json:"limit"`
	ScannedModels int                 `json:"scanned_models"`
	// Truncated reports that the identity scan hit its bound; the total is not
	// the complete organization inventory.
	Truncated bool `json:"truncated"`
}

// FilterModelAddresses keeps rows whose host, canonical address, model sample
// or product matches query. Matching is case-insensitive.
func FilterModelAddresses(entries []ModelAddressEntry, query string) []ModelAddressEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return entries
	}
	out := make([]ModelAddressEntry, 0, len(entries))
	for _, entry := range entries {
		if addressEntryMatches(entry, query) {
			out = append(out, entry)
		}
	}
	return out
}

func addressEntryMatches(entry ModelAddressEntry, query string) bool {
	if strings.Contains(strings.ToLower(entry.Host), query) ||
		strings.Contains(strings.ToLower(entry.Address), query) {
		return true
	}
	for _, model := range entry.Models {
		if strings.Contains(strings.ToLower(model), query) {
			return true
		}
	}
	for _, product := range entry.Products {
		if strings.Contains(strings.ToLower(product), query) {
			return true
		}
	}
	return false
}

// AddressKeysFor returns the canonical address keys of the given rows, for
// joining egress state without querying addresses outside the page.
func AddressKeysFor(keysByAuthority map[string][]string, entries []ModelAddressEntry) []string {
	seen := make(map[string]struct{})
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		for _, key := range keysByAuthority[addressAuthorityKey(entry.Host, entry.Port)] {
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// egressLayerState and egressObservedState mirror the agent report jsonb
// without importing the generated wire types.
type egressLayerState struct {
	Layer string `json:"layer"`
	State string `json:"state"`
}

type egressObservedState struct {
	State string `json:"state"`
}

type addressAggregate struct {
	entry    ModelAddressEntry
	products map[string]struct{}
	models   map[string]struct{}
	keys     map[string]struct{}
}

// AggregateModelAddresses folds model identities and their reported address
// evidence into one row per host:port. It also returns the canonical address
// keys per group so the caller can join egress state.
func AggregateModelAddresses(items []ModelEndpointUsage) ([]ModelAddressEntry, map[string][]string) {
	groups := make(map[string]*addressAggregate)
	for _, item := range items {
		seenAuthority := make(map[string]struct{})
		for _, raw := range item.Addresses {
			canonical := NormalizeModelAddress(raw)
			if canonical == "" {
				continue
			}
			host, port, ok := splitCanonicalModelAddress(canonical)
			if !ok {
				continue
			}
			key := addressAuthorityKey(host, port)
			group, exists := groups[key]
			if !exists {
				group = &addressAggregate{
					entry: ModelAddressEntry{
						Address:      canonical,
						Host:         host,
						Port:         port,
						AddressClass: ClassifyEndpoint(canonical),
					},
					products: make(map[string]struct{}),
					models:   make(map[string]struct{}),
					keys:     make(map[string]struct{}),
				}
				groups[key] = group
			}
			group.keys[canonical] = struct{}{}
			if _, duplicate := seenAuthority[key]; !duplicate {
				seenAuthority[key] = struct{}{}
				group.entry.ModelCount++
				if name := strings.TrimSpace(item.Name); name != "" {
					group.models[name] = struct{}{}
				}
			}
			for _, product := range item.Products {
				if product.AgentProduct != "" {
					group.products[product.AgentProduct] = struct{}{}
				}
			}
		}
	}

	entries := make([]ModelAddressEntry, 0, len(groups))
	keysByAuthority := make(map[string][]string, len(groups))
	for key, group := range groups {
		group.entry.Products = sortedStrings(group.products)
		models := sortedStrings(group.models)
		if len(models) > 5 {
			models = models[:5]
		}
		group.entry.Models = models
		entries = append(entries, group.entry)
		keysByAuthority[key] = sortedStrings(group.keys)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Host == entries[j].Host {
			return entries[i].Port < entries[j].Port
		}
		return entries[i].Host < entries[j].Host
	})
	return entries, keysByAuthority
}

// ApplyModelAddressEgress attaches latest egress evidence grouped by
// host:port. Records for addresses outside the inventory are ignored.
func ApplyModelAddressEgress(entries []ModelAddressEntry, records []ModelEgressRecord) []ModelAddressEntry {
	if len(entries) == 0 || len(records) == 0 {
		return entries
	}
	type egressAggregate struct {
		summary     ModelAddressEgress
		endpoints   map[string]struct{}
		applied     map[string]struct{}
		expectation string
		observedAt  time.Time
	}
	groups := make(map[string]*egressAggregate)
	for _, record := range records {
		key := addressAuthorityKey(strings.Trim(record.Host, "[]"), record.Port)
		group, exists := groups[key]
		if !exists {
			group = &egressAggregate{
				endpoints: make(map[string]struct{}),
				applied:   make(map[string]struct{}),
			}
			groups[key] = group
		}
		if record.EndpointID != "" {
			group.endpoints[record.EndpointID] = struct{}{}
		}
		applied := false
		if len(record.Enforcement) > 0 {
			var layers []egressLayerState
			if json.Unmarshal(record.Enforcement, &layers) == nil {
				for _, layer := range layers {
					if layer.State != "applied" && layer.State != "partial" {
						continue
					}
					applied = true
					if layer.Layer != "" {
						group.applied[layer.Layer] = struct{}{}
					}
				}
			}
		}
		switch {
		case record.DeliveryState == "withheld":
			group.summary.Withheld++
		case record.Expectation == "block" && applied:
			group.summary.Blocked++
		case record.Expectation == "block":
			group.summary.Unenforced++
		case record.Expectation == "observe":
			group.summary.Observe++
		case record.Expectation == "allow":
			group.summary.Allowed++
		}
		if expectationRank(record.Expectation) > expectationRank(group.expectation) {
			group.expectation = record.Expectation
		}
		if len(record.Observed) > 0 {
			var observed egressObservedState
			if json.Unmarshal(record.Observed, &observed) == nil &&
				observed.State != "" && record.ObservedAt.After(group.observedAt) {
				observedAt := record.ObservedAt
				group.summary.ObservedState = observed.State
				group.summary.ObservedAt = &observedAt
				group.observedAt = record.ObservedAt
			}
		}
	}
	for i := range entries {
		key := addressAuthorityKey(entries[i].Host, entries[i].Port)
		group := groups[key]
		if group == nil {
			continue
		}
		group.summary.EndpointCount = len(group.endpoints)
		group.summary.Expectation = group.expectation
		group.summary.AppliedLayers = sortedStrings(group.applied)
		summary := group.summary
		entries[i].Egress = &summary
	}
	return entries
}

func splitCanonicalModelAddress(canonical string) (string, int, bool) {
	parsed, err := url.Parse(canonical)
	if err != nil || parsed.Hostname() == "" {
		return "", 0, false
	}
	port := 0
	if raw := parsed.Port(); raw != "" {
		port, err = strconv.Atoi(raw)
		if err != nil {
			return "", 0, false
		}
	}
	if port == 0 {
		if parsed.Scheme == "https" {
			port = 443
		} else {
			port = 80
		}
	}
	return parsed.Hostname(), port, true
}

// addressAuthorityKey groups http/https addresses by host:port. Scheme is not
// part of the key because egress rules match authority, not scheme.
func addressAuthorityKey(host string, port int) string {
	return strings.TrimRight(strings.Trim(host, "[]"), ".") + "|" + strconv.Itoa(port)
}

func expectationRank(value string) int {
	switch value {
	case "block":
		return 3
	case "observe":
		return 2
	case "allow":
		return 1
	}
	return 0
}

func sortedStrings(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
