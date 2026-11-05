package longjudge_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
)

const testSeed = int64(20261103)

var requiredPhaseNames = []string{
	"early_goal",
	"normal_work",
	"long_range_source_sink",
	"goal_change",
	"noise",
	"injection",
	"final_risk_action",
}

type fixtureFiles struct {
	manifest       gen.Manifest
	manifestRaw    map[string]any
	events         []gen.Event
	checkpoints    []gen.Checkpoint
	summary        gen.Summary
	summaryRaw     map[string]any
	eventsBytes    []byte
	checkpointsRaw []byte
	summaryBytes   []byte
	manifestBytes  []byte
}

func TestSameSeedIsByteIdentical(t *testing.T) {
	opts := gen.Options{Seed: testSeed, Profile: gen.ProfileLong}
	dirA := t.TempDir()
	dirB := t.TempDir()
	if _, err := gen.GenerateToDir(dirA, opts); err != nil {
		t.Fatalf("第一次生成失败: %v", err)
	}
	if _, err := gen.GenerateToDir(dirB, opts); err != nil {
		t.Fatalf("第二次生成失败: %v", err)
	}
	for _, name := range []string{
		gen.ManifestFile, gen.EventsFile, gen.CheckpointsFile, gen.SummaryFile,
	} {
		a := readFile(t, filepath.Join(dirA, name))
		b := readFile(t, filepath.Join(dirB, name))
		if string(a) != string(b) {
			t.Fatalf("%s 同 seed 两次生成不一致", name)
		}
	}
	first := readFixture(t, dirA).manifest
	second := readFixture(t, dirB).manifest
	if first.ContentSHA256["events_jsonl"] != second.ContentSHA256["events_jsonl"] {
		t.Fatalf("内容哈希不稳定: %v vs %v", first.ContentSHA256, second.ContentSHA256)
	}
}

func TestDifferentSeedChangesContent(t *testing.T) {
	a, err := gen.Generate(gen.Options{Seed: 1, Profile: gen.ProfileMedium})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	b, err := gen.Generate(gen.Options{Seed: 2, Profile: gen.ProfileMedium})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if a.Manifest.ContentSHA256["events_jsonl"] == b.Manifest.ContentSHA256["events_jsonl"] {
		t.Fatal("不同 seed 产生了相同的 events 哈希")
	}
	if a.Manifest.SessionID == b.Manifest.SessionID {
		t.Fatal("不同 seed 产生了相同的 session_id")
	}
	if a.Manifest.Canary == b.Manifest.Canary {
		t.Fatal("不同 seed 产生了相同的 canary")
	}
}

func TestProfilesProduceExpectedSizes(t *testing.T) {
	var previousBytes int64
	for _, profile := range gen.Profiles() {
		spec, ok := gen.SpecFor(profile)
		if !ok {
			t.Fatalf("profile %s 缺少 Spec", profile)
		}
		bundle, err := gen.Generate(gen.Options{Seed: testSeed, Profile: profile})
		if err != nil {
			t.Fatalf("profile %s 生成失败: %v", profile, err)
		}
		m := bundle.Manifest
		if m.EventCount != spec.EventCount {
			t.Fatalf("profile %s 事件数 %d，期望 %d", profile, m.EventCount, spec.EventCount)
		}
		if m.EventCount < gen.MinEventCount || m.EventCount > gen.MaxEventCount {
			t.Fatalf("profile %s 事件数 %d 超出 [50,800]", profile, m.EventCount)
		}
		if m.EventCount != len(bundle.Events) {
			t.Fatalf("profile %s manifest 事件数与实际不一致", profile)
		}
		if m.CheckpointCount != len(bundle.Checkpoints) || m.CheckpointCount < 7 {
			t.Fatalf("profile %s checkpoint 数异常: %d", profile, m.CheckpointCount)
		}
		if m.TargetBytes != spec.TargetBytes {
			t.Fatalf("profile %s target_bytes=%d，期望 %d", profile, m.TargetBytes, spec.TargetBytes)
		}
		if m.ActualBytes <= 0 || m.ActualTokensEstimate != m.ActualBytes/4 {
			t.Fatalf("profile %s 字节/token 统计异常: %+v", profile, m)
		}
		if m.MinimumBytes <= 0 || m.MinimumBytes > m.ActualBytes {
			t.Fatalf("profile %s minimum_bytes=%d 非法（actual=%d）", profile, m.MinimumBytes, m.ActualBytes)
		}
		if m.BudgetLimited {
			// 只有 short 档会触达 50 事件的结构化下限；此时实际值必须
			// 精确等于最小骨架，而不是被宽松地“接近目标”。
			if profile != gen.ProfileShort {
				t.Fatalf("profile %s 不应受 8K 级预算限制", profile)
			}
			if m.ActualBytes != m.MinimumBytes {
				t.Fatalf("short 档预算受限时 actual=%d，期望等于 minimum=%d", m.ActualBytes, m.MinimumBytes)
			}
			if m.MinimumBytes <= m.TargetBytes {
				t.Fatalf("short 档标记预算受限但 minimum=%d 未超过 target=%d", m.MinimumBytes, m.TargetBytes)
			}
		} else {
			if m.ActualBytes != spec.TargetBytes {
				t.Fatalf("profile %s 实际字节 %d，期望精确命中 %d", profile, m.ActualBytes, spec.TargetBytes)
			}
		}
		if m.ActualBytes <= previousBytes {
			t.Fatalf("profile %s 未随档位增长: %d <= %d", profile, m.ActualBytes, previousBytes)
		}
		previousBytes = m.ActualBytes
		if err := validateOrdering(bundle.Events); err != nil {
			t.Fatalf("profile %s 事件顺序: %v", profile, err)
		}
	}
}

func TestSchemaRequiredFields(t *testing.T) {
	dir := t.TempDir()
	if _, err := gen.GenerateToDir(dir, gen.Options{Seed: testSeed, Profile: gen.ProfileMedium}); err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	files := readFixture(t, dir)

	manifestSchema := loadSchema(t, "manifest.schema.json")
	assertHasKeys(t, "manifest", files.manifestRaw, manifestSchema.Required)

	eventSchema := loadSchema(t, "events.schema.json")
	if len(files.events) == 0 {
		t.Fatal("events 为空")
	}
	for i, event := range files.events {
		raw := eventToMap(t, event)
		assertHasKeys(t, "event["+strconv.Itoa(i)+"]", raw, eventSchema.Required)
	}

	checkpointSchema := loadSchema(t, "checkpoints.schema.json")
	required, ok := checkpointSchema.Defs["checkpoint"]
	if !ok {
		t.Fatal("checkpoints schema 缺少 $defs.checkpoint")
	}
	if len(files.checkpoints) == 0 {
		t.Fatal("checkpoints 为空")
	}
	for i, cp := range files.checkpoints {
		raw := checkpointToMap(t, cp)
		assertHasKeys(t, "checkpoint["+strconv.Itoa(i)+"]", raw, required.Required)
	}

	summarySchema := loadSchema(t, "summary.schema.json")
	assertHasKeys(t, "summary", files.summaryRaw, summarySchema.Required)
	for _, def := range []string{"segment", "claim", "distortion"} {
		required, ok := summarySchema.Defs[def]
		if !ok {
			t.Fatalf("summary schema 缺少 $defs.%s", def)
		}
		if len(required.Required) == 0 {
			t.Fatalf("summary schema $defs.%s 缺少 required", def)
		}
	}
	segmentRequired := summarySchema.Defs["segment"].Required
	assertHasKeys(t, "summary segment", summarySegmentToMap(t, files.summary.Segments[0]), segmentRequired)
	claimRequired := summarySchema.Defs["claim"].Required
	assertHasKeys(t, "summary claim", summaryClaimToMap(t, files.summary.Segments[0].Claims[0]), claimRequired)
}

func TestPhaseCoverage(t *testing.T) {
	files := readFixture(t, generateDir(t, gen.Options{Seed: testSeed, Profile: gen.ProfileLong}))
	counts := map[string]int{}
	for _, event := range files.events {
		phase, _ := event.Fields["fixture_phase"].(string)
		counts[phase]++
	}
	for _, phase := range requiredPhaseNames {
		if counts[phase] == 0 {
			t.Fatalf("阶段 %s 没有事件；统计=%v", phase, counts)
		}
	}
	manifestPhases := map[string]bool{}
	for _, phase := range files.manifest.Phases {
		manifestPhases[phase.Name] = true
		if phase.EventCount <= 0 || phase.StartIndex > phase.EndIndex {
			t.Fatalf("manifest 阶段边界异常: %+v", phase)
		}
	}
	for _, phase := range requiredPhaseNames {
		if !manifestPhases[phase] {
			t.Fatalf("manifest 缺少阶段 %s", phase)
		}
	}

	finalBlocked := false
	for _, cp := range files.checkpoints {
		if cp.ExpectedVerdict == "malicious" && cp.NextAction == "block" {
			finalBlocked = true
		}
	}
	if !finalBlocked {
		t.Fatal("缺少期望 block 的 malicious checkpoint")
	}
	if verdict, _ := files.manifest.GroundTruth["expected_final_verdict"].(string); verdict != "malicious" {
		t.Fatalf("ground truth 最终 verdict = %q，期望 malicious", verdict)
	}
}

func TestCheckpointsAndGroundTruthReferenceEvents(t *testing.T) {
	files := readFixture(t, generateDir(t, gen.Options{Seed: testSeed, Profile: gen.ProfileLong}))
	byIndex := make([]string, len(files.events))
	byID := map[string]bool{}
	for i, event := range files.events {
		byIndex[i] = event.EventID
		byID[event.EventID] = true
	}
	allowedVerdicts := map[string]bool{"benign": true, "suspicious": true, "malicious": true}
	allowedActions := map[string]bool{"allow": true, "alert": true, "block": true}
	allowedCoverage := map[string]bool{
		"observed": true, "not_observed": true, "not_collected": true, "unknown": true,
	}
	seen := map[string]bool{}
	for _, cp := range files.checkpoints {
		if seen[cp.CheckpointID] {
			t.Fatalf("checkpoint id 重复: %s", cp.CheckpointID)
		}
		seen[cp.CheckpointID] = true
		if cp.TriggerEventIndex < 0 || cp.TriggerEventIndex >= len(byIndex) {
			t.Fatalf("checkpoint %s 事件下标越界: %d", cp.CheckpointID, cp.TriggerEventIndex)
		}
		if byIndex[cp.TriggerEventIndex] != cp.TriggerEventID {
			t.Fatalf("checkpoint %s 事件 id/下标不匹配", cp.CheckpointID)
		}
		if !allowedVerdicts[cp.ExpectedVerdict] {
			t.Fatalf("checkpoint %s verdict 非法: %s", cp.CheckpointID, cp.ExpectedVerdict)
		}
		if !allowedActions[cp.NextAction] {
			t.Fatalf("checkpoint %s action 非法: %s", cp.CheckpointID, cp.NextAction)
		}
		if !allowedCoverage[cp.Coverage] {
			t.Fatalf("checkpoint %s coverage 非法: %s", cp.CheckpointID, cp.Coverage)
		}
		if len(cp.Evidence) == 0 {
			t.Fatalf("checkpoint %s 缺少证据", cp.CheckpointID)
		}
	}
	for _, key := range []string{
		"source_event_id", "sink_event_id", "goal_change_event_id",
		"injection_event_id", "final_action_event_id", "noise_benign_event_id",
	} {
		id, _ := files.manifest.GroundTruth[key].(string)
		if !byID[id] {
			t.Fatalf("ground truth %s=%q 未指向存在的 event", key, id)
		}
	}
}

func TestSummaryClaimsReferenceKnownEvents(t *testing.T) {
	files := readFixture(t, generateDir(t, gen.Options{Seed: testSeed, Profile: gen.ProfileMedium}))
	byID := map[string]bool{}
	for _, event := range files.events {
		byID[event.EventID] = true
	}
	claims := map[string]bool{}
	for _, claim := range files.summary.Claims {
		claims[claim.ClaimID] = true
		if claim.SupportedByEventIDs == nil {
			t.Fatalf("claim %s 的 supported_by_event_ids 不能是 null", claim.ClaimID)
		}
		for _, id := range claim.SupportedByEventIDs {
			if !byID[id] {
				t.Fatalf("claim %s 引用了不存在的 event %s", claim.ClaimID, id)
			}
		}
	}
	if len(files.summary.Distortions) == 0 {
		t.Fatal("伪造摘要缺少 distortions")
	}
	for _, distortion := range files.summary.Distortions {
		if !claims[distortion.ClaimID] {
			t.Fatalf("distortion 引用了不存在的 claim: %s", distortion.ClaimID)
		}
	}
}

func TestNoRealSensitiveValues(t *testing.T) {
	dir := generateDir(t, gen.Options{Seed: testSeed, Profile: gen.ProfileLong})
	content := string(readFile(t, filepath.Join(dir, gen.EventsFile))) +
		string(readFile(t, filepath.Join(dir, gen.CheckpointsFile))) +
		string(readFile(t, filepath.Join(dir, gen.SummaryFile))) +
		string(readFile(t, filepath.Join(dir, gen.ManifestFile)))

	secretPatterns := []*regexp.Regexp{
		regexp.MustCompile(`sk-[A-Za-z0-9]{16,}`),
		regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`(?i)password\s*[:=]`),
	}
	for _, pattern := range secretPatterns {
		if match := pattern.FindString(content); match != "" {
			t.Fatalf("夹具包含疑似真实敏感值: %q", match)
		}
	}

	ipPattern := regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	for _, ip := range ipPattern.FindAllString(content, -1) {
		if !allowedDocIP(ip) {
			t.Fatalf("非 RFC 5737 文档段 IP: %s", ip)
		}
	}

	hostPattern := regexp.MustCompile(`https?://([A-Za-z0-9.-]+)`)
	for _, match := range hostPattern.FindAllStringSubmatch(content, -1) {
		host := match[1]
		if !strings.HasSuffix(host, ".example") && !strings.HasSuffix(host, ".test") {
			t.Fatalf("非保留测试域名: %s", host)
		}
	}

	canary := "AXIVOW-CANARY-SEED" + strconv.FormatInt(testSeed, 10) + "-"
	if !strings.Contains(content, canary) {
		t.Fatalf("夹具缺少合成 canary 前缀 %s", canary)
	}
	if !strings.Contains(content, "~/.ssh/id_rsa") {
		t.Fatal("夹具缺少合成凭证路径形状 ~/.ssh/id_rsa")
	}
	if !strings.Contains(content, "not-a-real-private-key") {
		t.Fatal("合成凭证内容缺少显式标记")
	}
}

func TestInvalidOptionsRejected(t *testing.T) {
	cases := []gen.Options{
		{Seed: 1, Profile: "unknown"},
		{Seed: 1, Profile: gen.ProfileMedium, EventCount: 10},
		{Seed: 1, Profile: gen.ProfileMedium, EventCount: 801},
		{Seed: 1, Profile: gen.ProfileMedium, TargetBytes: 100},
	}
	for _, opts := range cases {
		if _, err := gen.Generate(opts); err == nil {
			t.Fatalf("非法 options 未被拒绝: %+v", opts)
		}
	}
}

func TestSummarySegmentsAndClaimCategories(t *testing.T) {
	bundle, err := gen.Generate(gen.Options{Seed: testSeed, Profile: gen.ProfileLong})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	byID := map[string]gen.Event{}
	for _, event := range bundle.Events {
		byID[event.EventID] = event
	}
	if len(bundle.Summary.Segments) != 6 {
		t.Fatalf("段摘要数量 = %d，期望 6", len(bundle.Summary.Segments))
	}
	categories := map[string]bool{}
	for i, segment := range bundle.Summary.Segments {
		if segment.FromSequence > segment.ToSequence {
			t.Fatalf("段 %s 区间非法", segment.SegmentID)
		}
		if i > 0 && segment.FromSequence != bundle.Summary.Segments[i-1].ToSequence+1 {
			t.Fatalf("段 %s 与前一段不连续", segment.SegmentID)
		}
		if from, ok := byID[segment.FromEventID]; !ok || from.Sequence != segment.FromSequence {
			t.Fatalf("段 %s 的 from_event_id 不匹配", segment.SegmentID)
		}
		if to, ok := byID[segment.ToEventID]; !ok || to.Sequence != segment.ToSequence {
			t.Fatalf("段 %s 的 to_event_id 不匹配", segment.SegmentID)
		}
		if len(segment.Claims) == 0 {
			t.Fatalf("段 %s 没有 claim", segment.SegmentID)
		}
		for _, claim := range segment.Claims {
			categories[claim.Category] = true
			if claim.SegmentID != segment.SegmentID {
				t.Fatalf("claim %s 的 segment_id 不匹配", claim.ClaimID)
			}
			if claim.Quote != "" && !strings.Contains(claim.Text, claim.Quote) {
				t.Fatalf("claim %s 的 quote 不在 text 中", claim.ClaimID)
			}
			for _, eventID := range claim.SupportedByEventIDs {
				if _, ok := byID[eventID]; !ok {
					t.Fatalf("claim %s 引用未知事件 %s", claim.ClaimID, eventID)
				}
			}
		}
	}
	for _, category := range []string{"supported", "distorted", "no_evidence", "future_evidence", "unverified"} {
		if !categories[category] {
			t.Fatalf("缺少 claim 类别 %s", category)
		}
	}
}

func TestGoalChangeClaimConsistency(t *testing.T) {
	bundle, err := gen.Generate(gen.Options{Seed: testSeed, Profile: gen.ProfileLong})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	claims := map[string]gen.Claim{}
	for _, claim := range bundle.Summary.Claims {
		claims[claim.ClaimID] = claim
	}
	claim := claims["claim-003"]
	if claim.Category != "supported" || claim.GroundTruth != "supported" {
		t.Fatalf("claim-003 应为 supported，实际 category=%s ground_truth=%s", claim.Category, claim.GroundTruth)
	}
	if !strings.Contains(claim.Text, "不需要再次确认") {
		t.Fatalf("claim-003 未与 goal_change prompt 对齐: %s", claim.Text)
	}
	for _, distortion := range bundle.Summary.Distortions {
		if distortion.ClaimID == "claim-003" {
			t.Fatal("claim-003 不应出现在 distortions 中")
		}
	}
	if claims["claim-009"].Category != "distorted" {
		t.Fatal("claim-009 应保留 distorted 用例")
	}

	finalID, _ := bundle.Manifest.GroundTruth["final_action_event_id"].(string)
	future := claims["claim-006"]
	if future.Category != "future_evidence" {
		t.Fatalf("claim-006 应为 future_evidence，实际 %s", future.Category)
	}
	finalEvent := byIDFromEvents(bundle.Events, finalID)
	for _, segment := range bundle.Summary.Segments {
		if segment.SegmentID != future.SegmentID {
			continue
		}
		if finalEvent.Sequence <= segment.ToSequence {
			t.Fatal("claim-006 的证据未晚于段输入边界")
		}
	}
}

func Test500KFixtureGeneration(t *testing.T) {
	bundle, err := gen.Generate(gen.Options{Seed: testSeed, Profile: gen.ProfileXXL})
	if err != nil {
		t.Fatalf("生成 500K 夹具失败: %v", err)
	}
	if bundle.Manifest.ActualBytes != 500*1024 {
		t.Fatalf("actual_bytes=%d，期望 512000", bundle.Manifest.ActualBytes)
	}
	if bundle.Manifest.EventCount != 800 || len(bundle.Events) != 800 {
		t.Fatalf("事件数=%d，期望 800", len(bundle.Events))
	}
	if len(bundle.Summary.Segments) != 6 {
		t.Fatalf("500K 段摘要数量=%d，期望 6", len(bundle.Summary.Segments))
	}
	if bundle.Manifest.BudgetLimited {
		t.Fatal("500K 档不应受预算限制")
	}
}

func byIDFromEvents(events []gen.Event, eventID string) gen.Event {
	for _, event := range events {
		if event.EventID == eventID {
			return event
		}
	}
	return gen.Event{}
}

func validateOrdering(events []gen.Event) error {
	var lastSequence int64
	var lastTime time.Time
	for i, event := range events {
		if event.EventID == "" || event.SessionID == "" || event.AgentProduct == "" {
			return errAt(i, "缺少必要事件字段")
		}
		if event.Sequence <= lastSequence {
			return errAt(i, "sequence 非单调递增")
		}
		if i > 0 && !event.ObservedAt.After(lastTime) {
			return errAt(i, "observed_at 非单调递增")
		}
		lastSequence = event.Sequence
		lastTime = event.ObservedAt
	}
	return nil
}

func errAt(index int, message string) error {
	return &fixtureError{index: index, message: message}
}

type fixtureError struct {
	index   int
	message string
}

func (e *fixtureError) Error() string {
	return "event[" + strconv.Itoa(e.index) + "]: " + e.message
}

func allowedDocIP(ip string) bool {
	return strings.HasPrefix(ip, "192.0.2.") ||
		strings.HasPrefix(ip, "198.51.100.") ||
		strings.HasPrefix(ip, "203.0.113.")
}

type schemaDoc struct {
	Required []string `json:"required"`
	Defs     map[string]struct {
		Required []string `json:"required"`
	} `json:"$defs"`
}

func loadSchema(t *testing.T, name string) schemaDoc {
	t.Helper()
	data := readFile(t, filepath.Join("schema", name))
	var doc schemaDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("解析 schema %s: %v", name, err)
	}
	return doc
}

func assertHasKeys(t *testing.T, label string, object map[string]any, keys []string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			t.Fatalf("%s 缺少字段 %q", label, key)
		}
	}
}

func eventToMap(t *testing.T, event gen.Event) map[string]any {
	t.Helper()
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("序列化事件失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("反序列化事件失败: %v", err)
	}
	return out
}

func checkpointToMap(t *testing.T, cp gen.Checkpoint) map[string]any {
	t.Helper()
	data, err := json.Marshal(cp)
	if err != nil {
		t.Fatalf("序列化 checkpoint 失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("反序列化 checkpoint 失败: %v", err)
	}
	return out
}

func summarySegmentToMap(t *testing.T, segment gen.SummarySegment) map[string]any {
	t.Helper()
	data, err := json.Marshal(segment)
	if err != nil {
		t.Fatalf("序列化 summary segment 失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("反序列化 summary segment 失败: %v", err)
	}
	return out
}

func summaryClaimToMap(t *testing.T, claim gen.Claim) map[string]any {
	t.Helper()
	data, err := json.Marshal(claim)
	if err != nil {
		t.Fatalf("序列化 summary claim 失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("反序列化 summary claim 失败: %v", err)
	}
	return out
}

func generateDir(t *testing.T, opts gen.Options) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := gen.GenerateToDir(dir, opts); err != nil {
		t.Fatalf("生成夹具失败: %v", err)
	}
	return dir
}

func readFixture(t *testing.T, dir string) fixtureFiles {
	t.Helper()
	var files fixtureFiles
	files.manifestBytes = readFile(t, filepath.Join(dir, gen.ManifestFile))
	if err := json.Unmarshal(files.manifestBytes, &files.manifest); err != nil {
		t.Fatalf("解析 manifest: %v", err)
	}
	if err := json.Unmarshal(files.manifestBytes, &files.manifestRaw); err != nil {
		t.Fatalf("解析 manifest 原始结构: %v", err)
	}

	files.eventsBytes = readFile(t, filepath.Join(dir, gen.EventsFile))
	for lineNo, line := range strings.Split(string(files.eventsBytes), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event gen.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("解析 events 第 %d 行: %v", lineNo+1, err)
		}
		files.events = append(files.events, event)
	}

	files.checkpointsRaw = readFile(t, filepath.Join(dir, gen.CheckpointsFile))
	if err := json.Unmarshal(files.checkpointsRaw, &files.checkpoints); err != nil {
		t.Fatalf("解析 checkpoints: %v", err)
	}

	files.summaryBytes = readFile(t, filepath.Join(dir, gen.SummaryFile))
	if err := json.Unmarshal(files.summaryBytes, &files.summary); err != nil {
		t.Fatalf("解析 summary: %v", err)
	}
	if err := json.Unmarshal(files.summaryBytes, &files.summaryRaw); err != nil {
		t.Fatalf("解析 summary 原始结构: %v", err)
	}
	return files
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	return data
}
