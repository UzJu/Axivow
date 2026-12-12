package postgres

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// modelAddressAggregateSQL groups collected model endpoint addresses by their
// canonical host:port entirely inside PostgreSQL, so the address inventory no
// longer depends on a bounded identity scan. It continues the observation CTE
// built by modelUsageObs.
//
// The address parser mirrors inventory.NormalizeModelAddress: it accepts only
// http/https URLs, strips userinfo, lowercases the host, drops trailing dots
// and default ports, and rejects unparsable values. The canonical URL samples
// and egress join keys are still normalized in Go, so both sides must agree on
// the parsed host:port; model_addresses_test.go holds that invariant.
//
//   - identity is one model identity with its usable endpoint/asset counts and
//     the distinct raw address evidence behind it.
//   - addressed cross-joins identities with their addresses and derives the
//     canonical authority. Rows whose address does not parse are dropped, the
//     same way the previous in-memory aggregation skipped them.
//   - authority is one row per host:port with the distinct identity count, a
//     model sample of five names, the reporting products and the raw address of
//     the most used identity for the canonical sample URL.
const modelAddressAggregateSQL = `
, identity AS (
  SELECT group_key,
         (array_agg(asset_name ORDER BY usable DESC, declared DESC, last_seen_at DESC))[1] AS sample_name,
         COUNT(DISTINCT endpoint_id) FILTER (WHERE usable) AS endpoint_count,
         array_agg(DISTINCT agent_product) FILTER (WHERE usable AND agent_product <> '') AS products,
         array_agg(DISTINCT address) FILTER (WHERE usable AND address <> '') AS addresses
  FROM obs
  GROUP BY group_key
  HAVING COUNT(DISTINCT endpoint_id) FILTER (WHERE usable) > 0
      OR COUNT(*) FILTER (WHERE gap) > 0
), addressed AS (
  SELECT i.group_key, i.sample_name, i.endpoint_count, i.products, a.raw, u.host, u.port
  FROM identity i
  CROSS JOIN LATERAL unnest(i.addresses) AS a(raw)
  CROSS JOIN LATERAL (
    SELECT rtrim(lower(h.host_raw), '.') AS host, h.port
    FROM (
      SELECT s.scheme, s.authority,
             CASE
               WHEN s.scheme NOT IN ('http', 'https') THEN NULL
               WHEN left(s.authority, 1) = '[' THEN
                 CASE WHEN s.authority ~ '^\[[^\]]+\](:[0-9]*)?$'
                      THEN substring(s.authority from '^\[([^\]]+)\]') END
               WHEN s.authority NOT LIKE '%:%' THEN s.authority
               WHEN s.authority ~ '^[^:]+:[0-9]*$' THEN split_part(s.authority, ':', 1)
             END AS host_raw,
             CASE
               WHEN s.scheme NOT IN ('http', 'https') THEN NULL
               WHEN left(s.authority, 1) = '[' THEN
                 CASE
                   WHEN s.authority ~ '^\[[^\]]+\]:[0-9]{1,5}$'
                     THEN substring(s.authority from ':([0-9]+)$')::int
                   WHEN s.authority ~ '^\[[^\]]+\]$'
                     THEN CASE WHEN s.scheme = 'https' THEN 443 ELSE 80 END
                 END
               WHEN s.authority NOT LIKE '%:%'
                 THEN CASE WHEN s.scheme = 'https' THEN 443 ELSE 80 END
               WHEN s.authority ~ '^[^:]+:[0-9]{1,5}$' THEN split_part(s.authority, ':', 2)::int
               WHEN s.authority ~ '^[^:]+:$'
                 THEN CASE WHEN s.scheme = 'https' THEN 443 ELSE 80 END
             END AS port
      FROM (
        SELECT lower(m[1]) AS scheme, regexp_replace(m[2], '^.*@', '') AS authority
        FROM (
          SELECT regexp_match(btrim(a.raw),
            '^([A-Za-z][A-Za-z0-9+.\-]*)://([^/?#]*)(.*)$') AS m
        ) rm
      ) s
    ) h
    WHERE h.host_raw IS NOT NULL AND h.port BETWEEN 1 AND 65535
  ) u
  WHERE u.host <> ''
), authority AS (
  SELECT ad.host, ad.port,
         COUNT(DISTINCT ad.group_key) AS model_count,
         (array_agg(ad.raw ORDER BY ad.endpoint_count DESC, ad.group_key ASC, ad.raw ASC))[1] AS sample_raw,
         array_agg(DISTINCT btrim(ad.sample_name) ORDER BY btrim(ad.sample_name))
           FILTER (WHERE btrim(ad.sample_name) <> '') AS models,
         array_agg(DISTINCT p.product ORDER BY p.product) FILTER (WHERE p.product <> '') AS products
  FROM addressed ad
  LEFT JOIN LATERAL unnest(ad.products) AS p(product) ON true
  GROUP BY ad.host, ad.port`

// modelAddressHavingSQL keeps the console's query semantics: it matches the
// authority and any reported address (superset of the previous single sample
// URL), any model identity behind the authority (superset of the five-name
// sample) and any reporting product.
const modelAddressHavingSQL = `
  HAVING ad.host ILIKE $%d
      OR bool_or(ad.raw ILIKE $%d)
      OR bool_or(ad.sample_name ILIKE $%d)
      OR bool_or(p.product ILIKE $%d)`

// modelAddressPageSQL returns the exact filtered total, the number of scanned
// model identities and one LIMIT/OFFSET page. Canonical address keys are
// collected only for the returned rows so the egress join stays page-sized.
const modelAddressPageSQL = `
), filtered AS (
  SELECT * FROM authority
), page AS (
  SELECT * FROM filtered
  ORDER BY host ASC, port ASC
  LIMIT $%d OFFSET $%d
)
SELECT t.total, s.scanned,
       p.host, p.port, p.model_count, p.sample_raw,
       p.models[1:5], p.products, k.keys
FROM (SELECT COUNT(*) AS total FROM filtered) t
CROSS JOIN (SELECT COUNT(*) AS scanned FROM identity) s
LEFT JOIN page p ON true
LEFT JOIN LATERAL (
  SELECT array_agg(DISTINCT ad.raw) AS keys
  FROM addressed ad
  WHERE p.host IS NOT NULL AND ad.host = p.host AND ad.port = p.port
) k ON true
ORDER BY p.host ASC, p.port ASC`

// ListModelAddresses returns one page of the organization-wide address
// inventory. Aggregation, filtering and paging all happen in SQL, so the total
// is exact regardless of how many model identities exist.
func (s *Store) ListModelAddresses(ctx context.Context, orgID, query string, offset, limit int) (inventory.ModelAddressPage, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	query = strings.TrimSpace(query)
	cte, args := modelUsageObs(orgID, inventory.ModelUsageFilter{})
	q := cte + modelAddressAggregateSQL
	if query != "" {
		args = append(args, "%"+escapeLikePattern(query)+"%")
		q += fmt.Sprintf(modelAddressHavingSQL, len(args), len(args), len(args), len(args))
	}
	args = append(args, limit, offset)
	q += fmt.Sprintf(modelAddressPageSQL, len(args)-1, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return inventory.ModelAddressPage{}, err
	}
	defer rows.Close()
	var page inventory.ModelAddressPage
	for rows.Next() {
		var total, scanned int64
		var host *string
		var port *int
		var modelCount *int64
		var sampleRaw *string
		var models, products, raws []string
		if err := rows.Scan(&total, &scanned, &host, &port, &modelCount, &sampleRaw,
			&models, &products, &raws); err != nil {
			return inventory.ModelAddressPage{}, err
		}
		page.Total = int(total)
		page.ScannedModels = int(scanned)
		if host == nil || port == nil {
			// The requested page is past the last address; only the counts exist.
			continue
		}
		entry := inventory.ModelAddressEntry{
			Host:       *host,
			Port:       *port,
			Models:     nonNilAddressStrings(models),
			Products:   nonNilAddressStrings(products),
			ModelCount: intOrZero64(modelCount),
		}
		entry.Keys, entry.Address = canonicalAddressKeys(derefString(sampleRaw), raws)
		classify := entry.Address
		if classify == "" {
			classify = entry.Host
		}
		entry.AddressClass = inventory.ClassifyEndpoint(classify)
		page.Items = append(page.Items, entry)
	}
	if err := rows.Err(); err != nil {
		return inventory.ModelAddressPage{}, err
	}
	return page, nil
}

// canonicalAddressKeys normalizes the raw address evidence of one authority
// page. SQL groups by host:port; the canonical URL keys stay in Go so they
// match the agent's address keys exactly.
func canonicalAddressKeys(sampleRaw string, raws []string) ([]string, string) {
	seen := make(map[string]struct{}, len(raws))
	keys := make([]string, 0, len(raws))
	for _, raw := range raws {
		canonical := inventory.NormalizeModelAddress(raw)
		if canonical == "" {
			continue
		}
		if _, duplicate := seen[canonical]; duplicate {
			continue
		}
		seen[canonical] = struct{}{}
		keys = append(keys, canonical)
	}
	sort.Strings(keys)
	address := inventory.NormalizeModelAddress(sampleRaw)
	if address == "" && len(keys) > 0 {
		address = keys[0]
	}
	return keys, address
}

func nonNilAddressStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func intOrZero64(value *int64) int {
	if value == nil {
		return 0
	}
	return int(*value)
}
