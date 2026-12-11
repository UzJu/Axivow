package runtime

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// scrubFieldsWithProduct 是产品化脱敏实现：规则集与已知字段集相互独立，任一产品
// 都不会借用其他产品的字段覆盖声明。
func scrubFieldsWithProduct(set DetectorSet, product string, fields map[string]any, memo *ScanMemo) DLPResult {
	detections := map[string]*Detection{}
	sc := newScanContext(set, memo)
	out := make(map[string]any, len(fields))
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = scrubValue(set, fields[k], k, detections, sc)
	}

	result := DLPResult{Fields: out, Scan: sc.stats}
	knownFields := KnownFieldNamesFor(product)
	predeclared := make(map[string]bool, len(knownFields))
	for _, name := range knownFields {
		predeclared[name] = true
		if _, ok := fields[name]; !ok {
			result.Coverage = append(result.Coverage, FieldCoverage{
				Path: name, State: CoverageNotObserved, Reason: "该事件不提供此字段",
			})
			continue
		}
		// 已知字段同样要反映截断/未扫描状态，避免 observed 被误读为“已完整检查”。
		switch {
		case sc.truncated[name] != "":
			result.Coverage = append(result.Coverage, FieldCoverage{Path: name, State: CoverageTruncated, Reason: sc.truncated[name]})
		case sc.notCollected[name] != "":
			result.Coverage = append(result.Coverage, FieldCoverage{Path: name, State: CoverageNotCollected, Reason: sc.notCollected[name]})
		default:
			result.Coverage = append(result.Coverage, FieldCoverage{Path: name, State: CoverageObserved})
		}
	}
	result.Coverage = append(result.Coverage, sc.coverageItems(predeclared)...)
	for _, d := range detections {
		result.Detections = append(result.Detections, *d)
	}
	sort.Slice(result.Detections, func(i, j int) bool {
		if result.Detections[i].Field == result.Detections[j].Field {
			return result.Detections[i].Category < result.Detections[j].Category
		}
		return result.Detections[i].Field < result.Detections[j].Field
	})
	return result
}

func scrubValue(set DetectorSet, v any, path string, detections map[string]*Detection, sc *scanContext) any {
	switch t := v.(type) {
	case string:
		return scrubString(set, t, path, detections, sc)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = scrubValue(set, val, path+"."+k, detections, sc)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = scrubValue(set, val, path, detections, sc)
		}
		return out
	case json.Number, float64:
		// 数字可能承载银行卡号/证件号等：按十进制文本扫描，未命中时返回
		// 原始数值以保持 JSON 类型。
		return scrubNumber(set, v, path, detections, sc)
	case bool, nil:
		return v
	default:
		return v
	}
}

// scrubString 在单字符串上限与总预算内脱敏，并记录截断/未扫描状态。
// 未超限且已完整扫描的字符串会写入 memo（captureOriginal=true 时禁用）。
func scrubString(set DetectorSet, s, path string, detections map[string]*Detection, sc *scanContext) string {
	urlField := isURLField(path)
	limit := scrubStringLimit(path)
	if sc.memo != nil && len(s) <= limit {
		if entry, ok := sc.memo.lookup(s, urlField); ok {
			sc.stats.MemoHits++
			replayDetections(detections, path, entry.counts, entry.spans)
			return entry.scrubbed
		}
	}
	want := len(s)
	if want > limit {
		want = limit
	}
	allowed, exhausted := sc.budget.take(want)
	if exhausted {
		sc.stats.BytesSkipped += len(s)
		sc.stats.NotCollected++
		sc.notCollected[path] = budgetExhaustedReason
		return budgetExhaustedMarker
	}
	scanText := s
	truncatedSuffix := false
	if allowed < len(s) {
		cut := truncateAtRuneBoundary(s, allowed)
		sc.stats.BytesSkipped += len(s) - cut
		sc.stats.Truncated++
		if len(s) > limit {
			sc.truncated[path] = truncatedReason
		} else {
			sc.truncated[path] = budgetTruncatedReason
		}
		scanText = s[:cut]
		truncatedSuffix = true
	}
	sc.stats.BytesScanned += len(scanText)
	sc.stats.ScanCount++
	var counts map[string]int
	var spans map[string][]Span
	if sc.memo != nil {
		counts = map[string]int{}
		spans = map[string][]Span{}
	}
	scrubbed := scrubStringRules(set, scanText, path, detections, urlField, counts, spans)
	if truncatedSuffix {
		return scrubbed + truncatedTailMarker
	}
	if sc.memo != nil && len(s) <= limit {
		sc.memo.store(s, urlField, scrubbed, counts, spans)
	}
	return scrubbed
}

// scrubStringRules 按规则顺序扫描并改写文本。counts/spans 非 nil 时按
// category 记录接受的命中数与位置，供 ScanMemo 重放。
func scrubStringRules(set DetectorSet, s, path string, detections map[string]*Detection, urlField bool, counts map[string]int, spans map[string][]Span) string {
	out := s
	// tracker 把“逐步改写后的文本”偏移映射回字段原文；每次替换后同步更新。
	tracker := newOffsetTracker(len(s))
	// URL userinfo is a security signal in its own right (rt.egress.userinfo).
	// A PII detector may match the whole "user:pass@host" span; replacing that
	// span verbatim would also remove the "@", making the URL look like it had
	// no userinfo at all. Keep the structural "@" and host while the credential
	// itself stays redacted.
	var scratch scanScratch
	for _, d := range set.detectors {
		// 门在“当前改写文本”上求值；门为假时正则必然不匹配，直接跳过。
		if !d.gate.empty() && !d.gate.mayMatch(out, &scratch) {
			continue
		}
		if scrubRegexRunHook != nil {
			scrubRegexRunHook()
		}
		matches := d.re.FindAllStringIndex(out, -1)
		if len(matches) == 0 {
			continue
		}
		userinfoEnd := -1
		if urlField {
			if end, ok := urlUserinfoEnd(out); ok {
				userinfoEnd = end
			}
		}
		var b strings.Builder
		nb := &offsetBuilder{}
		last := 0
		changed := false
		for _, loc := range matches {
			b.WriteString(out[last:loc[0]])
			nb.copyRange(tracker, last, loc[0])
			match := out[loc[0]:loc[1]]
			// 已脱敏占位符不再被后续宽泛规则二次改写，避免特定分类被覆盖成宽泛分类。
			if strings.Contains(match, "[已脱敏:") {
				b.WriteString(match)
				nb.copyRange(tracker, loc[0], loc[1])
				last = loc[1]
				continue
			}
			accepted := (d.validate == nil || d.validate(match)) &&
				(d.context == nil || d.context(match, out, loc[0], loc[1]))
			if !accepted {
				b.WriteString(match)
				nb.copyRange(tracker, loc[0], loc[1])
				last = loc[1]
				continue
			}
			key := path + "\x00" + d.category
			if detections[key] == nil {
				detections[key] = &Detection{Category: d.category, Field: path}
			}
			det := detections[key]
			det.Count++
			if counts != nil {
				counts[d.category]++
			}
			// 记录命中在原文中的位置；映射不可用或已满 20 个时不追加。
			needDetSpan := len(det.Spans) < maxDetectionSpans
			needCacheSpan := spans != nil && len(spans[d.category]) < maxDetectionSpans
			if needDetSpan || needCacheSpan {
				if byteStart, byteEnd, ok := tracker.mapRange(loc[0], loc[1]); ok {
					if sp, ok := runeSpan(s, byteStart, byteEnd); ok {
						if needDetSpan {
							det.Spans = append(det.Spans, sp)
						}
						if needCacheSpan {
							spans[d.category] = append(spans[d.category], sp)
						}
					}
				}
			}
			if set.captureOriginal && det.Original == "" {
				det.Original, det.Truncated = captureOriginalSample(match)
			}
			placeholder := RedactionPlaceholder(d.category)
			if userinfoEnd >= 0 && loc[0] < userinfoEnd {
				// 只有匹配与 userinfo 分隔符重叠（或完全落在 userinfo 内）时才走结构化
				// 改写：保留结构性 "@" 及其后仍落在匹配内的 host 片段。只重写匹配区间，
				// 绝不把匹配之外的尾部整体拼回——那会重复拼接 URL，并把 "@" 之后
				// 的命中（如查询参数里的密钥）原样写回、绕过脱敏。改写后继续处理
				// 同一条规则的后续匹配。
				b.WriteString(urlRedactedToken)
				nb.synthetic(len(urlRedactedToken))
				if loc[1] > userinfoEnd {
					b.WriteString(out[userinfoEnd:loc[1]])
					// 保留的后缀仍是原文片段，映射保持正确。
					nb.copyRange(tracker, userinfoEnd, loc[1])
				}
				last = loc[1]
				changed = true
				continue
			}
			b.WriteString(placeholder)
			nb.synthetic(len(placeholder))
			last = loc[1]
			changed = true
		}
		b.WriteString(out[last:])
		nb.copyRange(tracker, last, len(out))
		out = b.String()
		if changed {
			// 映射溢出时 freeze 返回 nil：后续规则不再记录 spans（mapRange 失败），
			// 已记录的位置仍相对原文有效，保留给 memo 重放。
			tracker = nb.freeze()
		}
		// 文本已改写，门所用的折叠/数字缓存必须失效。
		scratch.reset()
	}
	if urlField {
		out = redactURLUserinfoPassword(out)
	}
	return out
}

// redactURLUserinfoPassword rewrites the password part of URL userinfo when no
// detector matched it. A URL carrying credentials is sensitive on its own; a
// short password such as "pass" may not match any secret rule, but leaving it
// in the event would still store the credential in the spool.
func redactURLUserinfoPassword(s string) string {
	at, ok := urlUserinfoEnd(s)
	if !ok {
		return s
	}
	start := strings.Index(s, "://")
	if start < 0 {
		return s
	}
	authStart := start + 3
	colon := strings.IndexByte(s[authStart:at], ':')
	if colon < 0 {
		return s
	}
	passStart := authStart + colon + 1
	if passStart >= at {
		return s
	}
	if s[passStart:at] == urlRedactedToken {
		return s
	}
	return s[:passStart] + urlRedactedToken + s[at:]
}

// urlRedactedToken replaces URL userinfo. It must stay URL-safe: brackets and
// colons make net/url reject the whole userinfo, which would hide the fact that
// the URL carried credentials.
const urlRedactedToken = "redacted"

// isURLField reports whether a hook field is a URL. Only tool_input.url-like
// paths get structural URL redaction; arbitrary text keeps whole-match masking.
func isURLField(path string) bool {
	return path == "url" || strings.HasSuffix(path, ".url")
}

// urlUserinfoEnd returns the index of the "@" separating URL userinfo from the
// host, when the string is a parseable URL carrying userinfo.
func urlUserinfoEnd(s string) (int, bool) {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return 0, false
	}
	start := strings.Index(s, "://")
	if start < 0 {
		return 0, false
	}
	authStart := start + 3
	at := strings.IndexByte(s[authStart:], '@')
	if at < 0 {
		return 0, false
	}
	return authStart + at, true
}
