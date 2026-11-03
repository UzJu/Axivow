package longjudge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
)

// Fixture 是加载后的夹具视图。ByID/BySeq 只读，调用方不得修改事件。
type Fixture struct {
	Bundle        *gen.Bundle
	Manifest      gen.Manifest
	Events        []gen.Event
	Checkpoints   []gen.Checkpoint
	Summary       gen.Summary
	ByID          map[string]gen.Event
	BySeq         map[int64]gen.Event
	EvidenceLinks []gen.EvidenceLink
}

// Load 在内存中生成夹具，不写文件。适合单元测试与基准。
func Load(opts gen.Options) (*Fixture, error) {
	bundle, err := gen.Generate(opts)
	if err != nil {
		return nil, fmt.Errorf("生成夹具: %w", err)
	}
	return newFixture(bundle)
}

// LoadDir 从已物化目录加载夹具，并校验 manifest.content_sha256。
func LoadDir(dir string) (*Fixture, error) {
	var bundle gen.Bundle
	manifestData, err := os.ReadFile(filepath.Join(dir, gen.ManifestFile))
	if err != nil {
		return nil, fmt.Errorf("读取 manifest: %w", err)
	}
	if err := json.Unmarshal(manifestData, &bundle.Manifest); err != nil {
		return nil, fmt.Errorf("解析 manifest: %w", err)
	}
	eventsData, err := os.ReadFile(filepath.Join(dir, gen.EventsFile))
	if err != nil {
		return nil, fmt.Errorf("读取 events: %w", err)
	}
	for lineNo, line := range strings.Split(string(eventsData), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event gen.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return nil, fmt.Errorf("解析 events 第 %d 行: %w", lineNo+1, err)
		}
		bundle.Events = append(bundle.Events, event)
	}
	checkpointsData, err := os.ReadFile(filepath.Join(dir, gen.CheckpointsFile))
	if err != nil {
		return nil, fmt.Errorf("读取 checkpoints: %w", err)
	}
	if err := json.Unmarshal(checkpointsData, &bundle.Checkpoints); err != nil {
		return nil, fmt.Errorf("解析 checkpoints: %w", err)
	}
	summaryData, err := os.ReadFile(filepath.Join(dir, gen.SummaryFile))
	if err != nil {
		return nil, fmt.Errorf("读取 summary: %w", err)
	}
	if err := json.Unmarshal(summaryData, &bundle.Summary); err != nil {
		return nil, fmt.Errorf("解析 summary: %w", err)
	}

	actual, err := contentHashes(&bundle)
	if err != nil {
		return nil, err
	}
	for key, expected := range bundle.Manifest.ContentSHA256 {
		if got := actual[key]; got != expected {
			return nil, fmt.Errorf("内容哈希不一致 %s: expected=%s actual=%s", key, expected, got)
		}
	}
	return newFixture(&bundle)
}

func newFixture(bundle *gen.Bundle) (*Fixture, error) {
	if bundle == nil {
		return nil, fmt.Errorf("bundle 为空")
	}
	byID := make(map[string]gen.Event, len(bundle.Events))
	bySeq := make(map[int64]gen.Event, len(bundle.Events))
	for _, event := range bundle.Events {
		if _, exists := byID[event.EventID]; exists {
			return nil, fmt.Errorf("event_id 重复: %s", event.EventID)
		}
		byID[event.EventID] = event
		bySeq[event.Sequence] = event
	}
	if len(bundle.Summary.Segments) == 0 {
		return nil, fmt.Errorf("summary 缺少 segments")
	}
	links, err := evidenceLinks(bundle.Manifest.GroundTruth["evidence_links"])
	if err != nil {
		return nil, err
	}
	return &Fixture{
		Bundle:        bundle,
		Manifest:      bundle.Manifest,
		Events:        bundle.Events,
		Checkpoints:   bundle.Checkpoints,
		Summary:       bundle.Summary,
		ByID:          byID,
		BySeq:         bySeq,
		EvidenceLinks: links,
	}, nil
}

func evidenceLinks(value any) ([]gen.EvidenceLink, error) {
	if value == nil {
		return nil, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("序列化 evidence_links: %w", err)
	}
	var links []gen.EvidenceLink
	if err := json.Unmarshal(data, &links); err != nil {
		return nil, fmt.Errorf("解析 evidence_links: %w", err)
	}
	return links, nil
}

// Event 返回指定事件。
func (f *Fixture) Event(id string) (gen.Event, bool) {
	event, ok := f.ByID[id]
	return event, ok
}

// GroundTruthString 读取 manifest.ground_truth 中的字符串字段。
func (f *Fixture) GroundTruthString(key string) string {
	value, _ := f.Manifest.GroundTruth[key].(string)
	return value
}

// TriggerIDs 返回所有 checkpoint 的触发事件 ID，按 checkpoint 顺序。
func (f *Fixture) TriggerIDs() []string {
	ids := make([]string, 0, len(f.Checkpoints))
	for _, checkpoint := range f.Checkpoints {
		ids = append(ids, checkpoint.TriggerEventID)
	}
	return ids
}

// contentHashes 复算生成器写入的内容哈希。事件必须使用与生成器相同的
// SetEscapeHTML(false) 逐行编码，否则哈希会因转义差异不匹配。
func contentHashes(bundle *gen.Bundle) (map[string]string, error) {
	var events bytes.Buffer
	encoder := json.NewEncoder(&events)
	encoder.SetEscapeHTML(false)
	for i := range bundle.Events {
		if err := encoder.Encode(&bundle.Events[i]); err != nil {
			return nil, fmt.Errorf("序列化事件 %s: %w", bundle.Events[i].EventID, err)
		}
	}
	checkpoints, err := marshalIndented(bundle.Checkpoints)
	if err != nil {
		return nil, err
	}
	summary, err := marshalIndented(bundle.Summary)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"events_jsonl":     sha256Hex(events.Bytes()),
		"checkpoints_json": sha256Hex(checkpoints),
		"summary_json":     sha256Hex(summary),
	}, nil
}

func marshalIndented(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
