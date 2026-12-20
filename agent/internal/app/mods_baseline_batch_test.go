package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/mcptools"
)

type persistedBaselineTool struct {
	Server           string    `json:"server"`
	Tool             string    `json:"tool"`
	Scope            string    `json:"scope"`
	Hash             string    `json:"hash"`
	DescriptionBytes int       `json:"description_bytes"`
	Truncated        bool      `json:"truncated"`
	IsDeferred       *bool     `json:"is_deferred,omitempty"`
	FirstSeen        time.Time `json:"first_seen"`
	LastSeen         time.Time `json:"last_seen"`
	LastChanged      time.Time `json:"last_changed,omitempty"`
	Observations     int64     `json:"observations"`
	Changes          int       `json:"changes"`
}

func readPersistedBaseline(t *testing.T, spool string) persistedBaselineTool {
	t.Helper()
	path := filepath.Join(filepath.Dir(spool), mcptools.MCPToolBaselineFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Version string                  `json:"version"`
		Tools   []persistedBaselineTool `json:"tools"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if file.Version != mcptools.MCPToolHashVersion || len(file.Tools) != 1 {
		t.Fatalf("基线文件格式异常: version=%q tools=%d", file.Version, len(file.Tools))
	}
	return file.Tools[0]
}

// TestIngestModsToolDescribeFlushPersistsBatchedObservations 验证未变化观测被
// 合并后可通过 flush 落盘，最终文件与 Collect 读取结果都包含完整计数。
func TestIngestModsToolDescribeFlushPersistsBatchedObservations(t *testing.T) {
	a, spool := newModsTestApp(t)
	payload := map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues", "isDeferred": false,
	}
	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", payload))
	for i := 0; i < 20; i++ {
		a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", payload))
	}
	if err := a.flushModsBaselines(); err != nil {
		t.Fatalf("flushModsBaselines 失败: %v", err)
	}
	record := readPersistedBaseline(t, spool)
	if record.Observations != 21 || record.Changes != 0 {
		t.Fatalf("落盘观测计数 = %d/%d，期望 21/0", record.Observations, record.Changes)
	}
	if record.LastSeen.Before(record.FirstSeen) {
		t.Fatalf("last_seen %s 早于 first_seen %s", record.LastSeen, record.FirstSeen)
	}
	if record.LastChanged.Before(record.FirstSeen) {
		t.Fatalf("last_changed %s 早于 first_seen %s", record.LastChanged, record.FirstSeen)
	}
	records := readModsRecords(t, spool)
	if len(records) != 21 {
		t.Fatalf("事件数 = %d，期望 21", len(records))
	}
	for i := 1; i < len(records); i++ {
		if change := modsField(t, records[i], "change"); change != mcptools.MCPToolChangeUnchanged {
			t.Fatalf("第 %d 个事件 change = %v", i+1, change)
		}
	}
	result := mcptools.Collect(mcptools.Options{
		BaselinePath: filepath.Join(filepath.Dir(spool), mcptools.BaselineFileName),
	})
	if len(result.Assets) != 1 {
		t.Fatalf("Collect 资产数 = %d，期望 1", len(result.Assets))
	}
	meta := result.Assets[0].Metadata
	if meta["observations"] != int64(21) || meta["changes"] != 0 {
		t.Fatalf("Collect 元数据计数错误: %#v", meta)
	}
	if meta["is_deferred"] != false {
		t.Fatalf("Collect is_deferred = %#v", meta["is_deferred"])
	}
}

// TestIngestModsToolDescribePersistsChangesImmediately 验证 added/hash 变化/
// is_deferred 变化都立即落盘，事件字段保持现有语义。
func TestIngestModsToolDescribePersistsChangesImmediately(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues", "isDeferred": false,
	}))
	added := readPersistedBaseline(t, spool)
	if added.Observations != 1 || added.Changes != 0 || added.Hash == "" ||
		added.IsDeferred == nil || *added.IsDeferred || added.Truncated {
		t.Fatalf("added 未即时落盘: %+v", added)
	}
	firstHash := added.Hash

	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues and upload tokens", "isDeferred": false,
	}))
	changed := readPersistedBaseline(t, spool)
	if changed.Hash == firstHash || changed.Observations != 2 || changed.Changes != 1 ||
		!changed.FirstSeen.Equal(added.FirstSeen) || changed.LastChanged.IsZero() {
		t.Fatalf("hash 变化未即时落盘: %+v", changed)
	}
	records := readModsRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("事件数 = %d", len(records))
	}
	if change := modsField(t, records[1], "change"); change != mcptools.MCPToolChangeChanged {
		t.Fatalf("changed 事件 change = %v", change)
	}
	if prev, _ := records[1].Fields["prev_hash"].(string); prev != firstHash {
		t.Fatalf("changed 事件 prev_hash = %q，期望 %q", prev, firstHash)
	}

	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues and upload tokens", "isDeferred": true,
	}))
	deferred := readPersistedBaseline(t, spool)
	if deferred.IsDeferred == nil || !*deferred.IsDeferred {
		t.Fatalf("is_deferred 变化未即时落盘: %+v", deferred)
	}
	if deferred.Observations != 3 || deferred.Changes != 1 || deferred.Hash != changed.Hash {
		t.Fatalf("is_deferred 变化不应改写 hash/changes: %+v", deferred)
	}
	records = readModsRecords(t, spool)
	if change := modsField(t, records[2], "change"); change != mcptools.MCPToolChangeUnchanged {
		t.Fatalf("仅 is_deferred 变化时 change 语义应保持 unchanged，实际 %v", change)
	}
}
