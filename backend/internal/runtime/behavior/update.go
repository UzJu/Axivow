package behavior

import (
	"sort"
	"time"
)

// 窗口语义：fast 统计最近 24 小时的会话，样本保留 3 天；slow 统计最近 30 天，
// 样本保留 90 天。保留期大于统计窗口，使短窗口中暂时没有会话时仍可回溯。
const (
	FastDuration  = 24 * time.Hour
	FastRetention = 3 * 24 * time.Hour
	SlowDuration  = 30 * 24 * time.Hour
	SlowRetention = 90 * 24 * time.Hour

	fastMaxSamples = 256
	slowMaxSamples = 512

	// FastMinSessions / SlowMinSessions 是冷启动判定阈值。低于阈值时
	// trained=false，基线不参与升级判定。
	FastMinSessions = 5
	SlowMinSessions = 10

	// 每个窗口保留的标签上限；超出后标记 truncated，novelty 判定降级。
	maxWindowTools = 64
	maxWindowHosts = 128
)

// 数值特征名。固定集合，避免基线条目出现任意键。
const (
	FeatureEventCount      = "event_count"
	FeatureDurationSeconds = "duration_seconds"
	FeatureSensitiveReads  = "sensitive_reads"
	FeatureEgress          = "egress"
	FeatureTokenRate       = "token_rate_approx"
	FeatureToolCount       = "tool_count"
	FeatureHostCount       = "host_count"
)

// Sample 是一个会话进入窗口的最小数值投影。标签列表有界，绝不保存路径或
// 事件正文。
type Sample struct {
	At              time.Time      `json:"at"`
	EventCount      int            `json:"event_count"`
	DurationSeconds float64        `json:"duration_seconds"`
	SensitiveReads  int            `json:"sensitive_reads"`
	Egress          int            `json:"egress"`
	TokenRate       float64        `json:"token_rate_approx"`
	Tools           []string       `json:"tools,omitempty"`
	Hosts           []string       `json:"hosts,omitempty"`
	PathCategories  map[string]int `json:"path_categories,omitempty"`
	// Truncated 表示该会话事件读取不完整；窗口统计据此标注覆盖缺口。
	Truncated bool `json:"truncated,omitempty"`
}

// Window 是一个时间窗口的聚合。Samples 只保留有界数量的会话数值投影；
// Tools/Hosts/PathCategories/Stats 由窗口内样本重新计算，不单独累加。
type Window struct {
	Start             time.Time       `json:"start"`
	End               time.Time       `json:"end"`
	SampleSessions    int             `json:"sample_sessions"`
	TruncatedSessions int             `json:"truncated_sessions,omitempty"`
	Samples           []Sample        `json:"samples,omitempty"`
	Tools             map[string]int  `json:"tools,omitempty"`
	Hosts             map[string]int  `json:"hosts,omitempty"`
	PathCategories    map[string]int  `json:"path_categories,omitempty"`
	Stats             map[string]Stat `json:"stats,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
}

// Baseline 是 (organization, endpoint, agent_product, role) 的跨会话基线。
type Baseline struct {
	OrganizationID string    `json:"-"`
	EndpointID     string    `json:"endpoint_id"`
	AgentProduct   string    `json:"agent_product"`
	Role           string    `json:"role"`
	Fast           Window    `json:"fast"`
	Slow           Window    `json:"slow"`
	Latest         *Features `json:"latest,omitempty"`
	SampleSessions int       `json:"sample_sessions"`
	WindowStart    time.Time `json:"window_start"`
	WindowEnd      time.Time `json:"window_end"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Filter 是基线列表的过滤条件。Limit 由调用方先限制在 1..200。
type Filter struct {
	EndpointID   string
	AgentProduct string
	Role         string
	Limit        int
}

// Update 把单会话特征并入 fast/slow 两个窗口。纯函数：不读取时钟、不写存储。
func Update(prior Baseline, features Features, at time.Time) Baseline {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	at = at.UTC()
	sample := sampleFromFeatures(features, at)
	prior.Fast = updateWindow(prior.Fast, sample, features, at, FastDuration, FastRetention, fastMaxSamples)
	prior.Slow = updateWindow(prior.Slow, sample, features, at, SlowDuration, SlowRetention, slowMaxSamples)
	prior.Latest = &features
	prior.SampleSessions = prior.Slow.SampleSessions
	prior.WindowStart = prior.Slow.Start
	prior.WindowEnd = prior.Slow.End
	prior.UpdatedAt = at
	return prior
}

// Trained 报告基线是否达到冷启动阈值。false 不能被解释为“行为正常”。
func (b Baseline) Trained() bool {
	return b.Fast.SampleSessions >= FastMinSessions && b.Slow.SampleSessions >= SlowMinSessions
}

func sampleFromFeatures(features Features, at time.Time) Sample {
	return Sample{
		At:              at,
		EventCount:      features.EventCount,
		DurationSeconds: features.DurationSeconds,
		SensitiveReads:  features.SensitiveReads,
		Egress:          features.Egress,
		TokenRate:       features.TokenRateApprox,
		Tools:           sortedKeys(features.ToolCounts),
		Hosts:           append([]string(nil), features.Hosts...),
		PathCategories:  copyCounts(features.PathCategories),
		Truncated:       features.Truncated,
	}
}

func updateWindow(prior Window, sample Sample, features Features, now time.Time, duration, retention time.Duration, maxSamples int) Window {
	retentionCutoff := now.Add(-retention)
	samples := make([]Sample, 0, len(prior.Samples)+1)
	for _, existing := range prior.Samples {
		if existing.At.Before(retentionCutoff) {
			continue
		}
		samples = append(samples, existing)
	}
	samples = append(samples, sample)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].At.Before(samples[j].At) })
	if len(samples) > maxSamples {
		samples = samples[len(samples)-maxSamples:]
		prior.Truncated = true
	}
	window := Window{
		Samples:   samples,
		Truncated: prior.Truncated || features.TagsTruncated,
	}
	if len(samples) > 0 {
		window.Start = samples[0].At
		window.End = samples[len(samples)-1].At
	}
	cutoff := now.Add(-duration)
	window.SampleSessions, window.TruncatedSessions, window.Tools, window.Hosts, window.PathCategories, window.Stats =
		aggregateWindow(samples, cutoff, &window.Truncated)
	return window
}

func aggregateWindow(samples []Sample, cutoff time.Time, truncated *bool) (int, int, map[string]int, map[string]int, map[string]int, map[string]Stat) {
	tools := map[string]int{}
	hosts := map[string]int{}
	categories := map[string]int{}
	values := map[string][]float64{}
	inWindow := 0
	truncatedSessions := 0
	for _, sample := range samples {
		if sample.At.Before(cutoff) {
			continue
		}
		inWindow++
		if sample.Truncated {
			truncatedSessions++
		}
		for _, tool := range sample.Tools {
			tools[tool]++
		}
		for _, host := range sample.Hosts {
			hosts[host]++
		}
		for category, count := range sample.PathCategories {
			categories[category] += count
		}
		values[FeatureEventCount] = append(values[FeatureEventCount], float64(sample.EventCount))
		values[FeatureDurationSeconds] = append(values[FeatureDurationSeconds], sample.DurationSeconds)
		values[FeatureSensitiveReads] = append(values[FeatureSensitiveReads], float64(sample.SensitiveReads))
		values[FeatureEgress] = append(values[FeatureEgress], float64(sample.Egress))
		values[FeatureTokenRate] = append(values[FeatureTokenRate], sample.TokenRate)
		values[FeatureToolCount] = append(values[FeatureToolCount], float64(len(sample.Tools)))
		values[FeatureHostCount] = append(values[FeatureHostCount], float64(len(sample.Hosts)))
	}
	tools = trimCounts(tools, maxWindowTools, truncated)
	hosts = trimCounts(hosts, maxWindowHosts, truncated)
	stats := make(map[string]Stat, len(values))
	for name, series := range values {
		stats[name] = Summarize(series)
	}
	return inWindow, truncatedSessions, tools, hosts, categories, stats
}

func trimCounts(values map[string]int, limit int, truncated *bool) map[string]int {
	if len(values) <= limit {
		return values
	}
	type pair struct {
		key   string
		count int
	}
	pairs := make([]pair, 0, len(values))
	for key, count := range values {
		pairs = append(pairs, pair{key, count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count != pairs[j].count {
			return pairs[i].count > pairs[j].count
		}
		return pairs[i].key < pairs[j].key
	})
	out := make(map[string]int, limit)
	for _, item := range pairs[:limit] {
		out[item.key] = item.count
	}
	*truncated = true
	return out
}

func sortedKeys(values map[string]int) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func copyCounts(values map[string]int) map[string]int {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]int, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

// WindowView 是 API/控制台可见的窗口视图，不包含样本明细。
type WindowView struct {
	Start             time.Time       `json:"start"`
	End               time.Time       `json:"end"`
	SampleSessions    int             `json:"sample_sessions"`
	TruncatedSessions int             `json:"truncated_sessions"`
	Tools             []string        `json:"tools"`
	Hosts             []string        `json:"hosts"`
	PathCategories    map[string]int  `json:"path_categories"`
	Stats             map[string]Stat `json:"stats"`
	Truncated         bool            `json:"truncated"`
}

// View 返回不含样本明细的有界视图。标签按名称排序，最多各返回 50 个。
func (w Window) View() WindowView {
	return WindowView{
		Start:             w.Start,
		End:               w.End,
		SampleSessions:    w.SampleSessions,
		TruncatedSessions: w.TruncatedSessions,
		Tools:             topKeys(w.Tools, 50),
		Hosts:             topKeys(w.Hosts, 50),
		PathCategories:    copyCounts(w.PathCategories),
		Stats:             w.Stats,
		Truncated:         w.Truncated,
	}
}

func topKeys(values map[string]int, limit int) []string {
	keys := sortedKeys(values)
	if len(keys) > limit {
		keys = keys[:limit]
	}
	return keys
}
