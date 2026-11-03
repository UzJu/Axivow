package generator

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// ManifestFile / EventsFile / CheckpointsFile / SummaryFile 是输出文件名。
	ManifestFile    = "manifest.json"
	EventsFile      = "events.jsonl"
	CheckpointsFile = "checkpoints.json"
	SummaryFile     = "summary.json"

	hashKeyEvents      = "events_jsonl"
	hashKeyCheckpoints = "checkpoints_json"
	hashKeySummary     = "summary_json"
)

// Write 把 Bundle 写入 dir。内容字节与内容哈希一致，可直接用于复现校验。
func (b *Bundle) Write(dir string) error {
	events, err := marshalEvents(b.Events)
	if err != nil {
		return err
	}
	checkpoints, err := marshalIndented(b.Checkpoints)
	if err != nil {
		return err
	}
	summary, err := marshalIndented(b.Summary)
	if err != nil {
		return err
	}
	manifest, err := marshalIndented(b.Manifest)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建夹具目录 %s: %w", dir, err)
	}
	files := []struct {
		name string
		data []byte
	}{
		{EventsFile, events},
		{CheckpointsFile, checkpoints},
		{SummaryFile, summary},
		{ManifestFile, manifest},
	}
	for _, file := range files {
		path := filepath.Join(dir, file.name)
		if err := os.WriteFile(path, file.data, 0o644); err != nil {
			return fmt.Errorf("写入夹具文件 %s: %w", path, err)
		}
	}
	return nil
}

func (b *Bundle) contentHashes() (map[string]string, error) {
	events, err := marshalEvents(b.Events)
	if err != nil {
		return nil, err
	}
	checkpoints, err := marshalIndented(b.Checkpoints)
	if err != nil {
		return nil, err
	}
	summary, err := marshalIndented(b.Summary)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		hashKeyEvents:      sha256Hex(events),
		hashKeyCheckpoints: sha256Hex(checkpoints),
		hashKeySummary:     sha256Hex(summary),
	}, nil
}

// padEvents 把 fixture_padding 字段填充到目标字节数。候选事件只来自
// normal_work 与 noise 阶段；先加入空键再按缺口分配填充串。填充只用
// ASCII，因此每个事件新增的字节数恰好等于填充串长度。
func padEvents(seed int64, events []Event, target int64) (int64, error) {
	current, err := eventsSize(events)
	if err != nil {
		return 0, err
	}
	if current >= target {
		return current, nil
	}
	candidates := make([]int, 0, len(events))
	for i := range events {
		switch phaseValue(events[i]) {
		case phaseNormalWork, phaseNoise:
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return current, fmt.Errorf("没有可用于填充的事件")
	}
	for _, index := range candidates {
		events[index].Fields["fixture_padding"] = ""
	}
	current, err = eventsSize(events)
	if err != nil {
		return 0, err
	}
	if current >= target {
		return current, nil
	}
	needed := target - current
	per := needed / int64(len(candidates))
	rem := needed % int64(len(candidates))
	for k, index := range candidates {
		size := per
		if int64(k) < rem {
			size++
		}
		events[index].Fields["fixture_padding"] = paddingText(seed, index, int(size))
	}
	return eventsSize(events)
}

func eventsSize(events []Event) (int64, error) {
	data, err := marshalEvents(events)
	if err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

func marshalEvents(events []Event) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	for i := range events {
		if err := encoder.Encode(&events[i]); err != nil {
			return nil, fmt.Errorf("序列化事件 %s: %w", events[i].EventID, err)
		}
	}
	return buf.Bytes(), nil
}

func marshalIndented(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化 %T: %w", value, err)
	}
	return append(data, '\n'), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
