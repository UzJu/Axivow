package memory

import (
	"sort"
	"time"
)

// DigestInput 是数据库侧有界聚合的结果，BuildDigest 只做确定性排序与裁剪。
type DigestInput struct {
	EventCount      int64
	ByEventKind     []Facet
	ByTool          []Facet
	Paths           []Facet
	URLHosts        []Facet
	KeyCounts       map[Kind]int64
	FirstObservedAt *time.Time
	LastObservedAt  *time.Time
}

const digestTopN = 5

// BuildDigest 生成确定性摘要：聚合项按次数倒序、值升序，路径与 host 只保留
// 前 5 项。所有数组保证非 nil，避免 API 返回 null。
func BuildDigest(in DigestInput) Digest {
	return Digest{
		EventCount:      in.EventCount,
		ByEventKind:     normalizeFacets(in.ByEventKind),
		ByTool:          normalizeFacets(in.ByTool),
		TopPaths:        topFacets(in.Paths, digestTopN),
		TopURLHosts:     topFacets(in.URLHosts, digestTopN),
		DenyCount:       in.KeyCounts[KindDeny],
		SensitiveCount:  in.KeyCounts[KindSensitive],
		HighRiskCount:   in.KeyCounts[KindHighRisk],
		ToolErrorCount:  in.KeyCounts[KindToolError],
		FirstObservedAt: cloneTime(in.FirstObservedAt),
		LastObservedAt:  cloneTime(in.LastObservedAt),
	}
}

// SnapshotInput 汇总快照所需的各部分；BuildSnapshot 负责覆盖声明与空数组语义。
type SnapshotInput struct {
	SessionID       string
	HasState        bool
	State           State
	Keys            []Key
	Recent          []Projection
	Digest          Digest
	KeysTruncated   bool
	RecentTruncated bool
	Now             time.Time
}

// BuildSnapshot 生成 API 响应。P0 固定 summary_available=false、
// summary_source=none；digest 单独表达确定性统计。
func BuildSnapshot(in SnapshotInput) Snapshot {
	keys := make([]Key, len(in.Keys))
	copy(keys, in.Keys)
	recent := make([]Projection, len(in.Recent))
	copy(recent, in.Recent)

	status := StatusPending
	coverage := Coverage{
		SummaryAvailable:  false,
		SummarySource:     SummarySourceNone,
		MissingFields:     []string{},
		TruncatedSections: []string{},
	}
	if in.HasState {
		status = in.State.Status
		if status == "" {
			status = StatusPending
		}
		coverage.EventsTotal = in.State.TotalEventCount
		coverage.EventsSelected = in.State.CoveredEventCount
		coverage.MissingFields = append(coverage.MissingFields, in.State.DegradedReasons...)
		coverage.EventsPurged = !in.State.RetentionUntil.IsZero() && in.State.RetentionUntil.Before(in.Now)
	}
	if in.KeysTruncated {
		coverage.TruncatedSections = append(coverage.TruncatedSections, "keys")
	}
	if in.RecentTruncated {
		coverage.TruncatedSections = append(coverage.TruncatedSections, "recent")
	}
	return Snapshot{
		SessionID: in.SessionID,
		Status:    status,
		Coverage:  coverage,
		Keys:      keys,
		Digest:    normalizeDigest(in.Digest),
		Recent:    recent,
	}
}

func normalizeDigest(d Digest) Digest {
	d.ByEventKind = normalizeFacets(d.ByEventKind)
	d.ByTool = normalizeFacets(d.ByTool)
	d.TopPaths = normalizeFacets(d.TopPaths)
	d.TopURLHosts = normalizeFacets(d.TopURLHosts)
	return d
}

func normalizeFacets(facets []Facet) []Facet {
	out := make([]Facet, 0, len(facets))
	for _, facet := range facets {
		if facet.Value == "" {
			continue
		}
		out = append(out, facet)
	}
	sortFacets(out)
	return out
}

func topFacets(facets []Facet, limit int) []Facet {
	out := normalizeFacets(facets)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func sortFacets(facets []Facet) {
	sort.SliceStable(facets, func(i, j int) bool {
		if facets[i].Count != facets[j].Count {
			return facets[i].Count > facets[j].Count
		}
		return facets[i].Value < facets[j].Value
	})
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
