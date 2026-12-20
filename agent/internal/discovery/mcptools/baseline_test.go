package mcptools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func boolValue(value bool) *bool { return &value }

func readBaselineFileForTest(t *testing.T, dir string) mcpToolBaselineFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, MCPToolBaselineFileName))
	if err != nil {
		t.Fatal(err)
	}
	var file mcpToolBaselineFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestBaselineUnchangedObservationsCoalesceWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		const simulatedWrite = time.Millisecond
		writes := 0
		totalBytes := 0
		var last []byte
		b.writeFile = func(data []byte) error {
			writes++
			totalBytes += len(data)
			last = append([]byte(nil), data...)
			time.Sleep(simulatedWrite)
			return nil
		}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		start := time.Now()
		obs, err := b.Observe(key, "hash-a", false, 10, boolValue(false), base)
		if err != nil {
			t.Fatal(err)
		}
		if obs.Change != MCPToolChangeAdded || !obs.FirstSeen || obs.Observations != 1 {
			t.Fatalf("首见观测 = %+v", obs)
		}
		if writes != 1 {
			t.Fatalf("首见应立即写入 1 次，实际 %d", writes)
		}
		var lastObs MCPToolObservation
		for i := 1; i <= 256; i++ {
			lastObs, err = b.Observe(key, "hash-a", false, 10, boolValue(false), base.Add(time.Duration(i)*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if lastObs.Change != MCPToolChangeUnchanged {
				t.Fatalf("第 %d 次 change = %q", i, lastObs.Change)
			}
			if lastObs.Observations != int64(i+1) {
				t.Fatalf("第 %d 次 observations = %d，期望 %d", i, lastObs.Observations, i+1)
			}
		}
		elapsed := time.Since(start)
		// 首见 1 次 + 达到批量阈值的 2 次（128/256），而不是逐条 257 次。
		if writes != 3 {
			t.Fatalf("写入次数 = %d，期望 3（批量合并）", writes)
		}
		if elapsed > 10*simulatedWrite {
			t.Fatalf("模拟写入总耗时 = %s，期望 <= %s（显著低于逐条写入 257ms）", elapsed, 10*simulatedWrite)
		}
		if len(last) == 0 {
			t.Fatal("未捕获落盘内容")
		}
		if totalBytes > 4*len(last) {
			t.Fatalf("累计写入字节 = %d，期望约为单份文件的 3 倍（单份 %d）", totalBytes, len(last))
		}
		if err := b.Flush(); err != nil {
			t.Fatal(err)
		}
		if writes != 3 {
			t.Fatalf("阈值已刷写后 Flush 不应再写盘，实际写入 %d 次", writes)
		}
		var file mcpToolBaselineFile
		if err := json.Unmarshal(last, &file); err != nil {
			t.Fatal(err)
		}
		if len(file.Tools) != 1 {
			t.Fatalf("工具数 = %d", len(file.Tools))
		}
		record := file.Tools[0]
		if record.Observations != 257 {
			t.Fatalf("落盘 observations = %d，期望 257", record.Observations)
		}
		if !record.LastSeen.Equal(base.Add(256 * time.Second)) {
			t.Fatalf("落盘 last_seen = %s，期望最新观测时间", record.LastSeen)
		}
		if !record.FirstSeen.Equal(base) || !record.LastChanged.Equal(base) {
			t.Fatalf("first_seen/last_changed 被意外改写: %+v", record)
		}
		if record.Changes != 0 || record.Hash != "hash-a" {
			t.Fatalf("未变化观测不应改写 hash/changes: %+v", record)
		}
	})
}

func TestBaselineChangedEvidencePersistsImmediately(t *testing.T) {
	dir := t.TempDir()
	b := &MCPToolBaseline{dir: dir}
	key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	obs, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Change != MCPToolChangeAdded || !obs.FirstSeen || obs.Observations != 1 || obs.Changes != 0 {
		t.Fatalf("added 观测 = %+v", obs)
	}
	file := readBaselineFileForTest(t, dir)
	if len(file.Tools) != 1 || file.Tools[0].Hash != "hash-a" || file.Tools[0].Observations != 1 {
		t.Fatalf("added 未即时持久化: %+v", file)
	}
	record := file.Tools[0]
	if !record.FirstSeen.Equal(t0) || !record.LastChanged.Equal(t0) || record.IsDeferred == nil || *record.IsDeferred {
		t.Fatalf("added 字段证据错误: %+v", record)
	}

	t1 := t0.Add(time.Minute)
	obs, err = b.Observe(key, "hash-a", false, 10, boolValue(false), t1)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Change != MCPToolChangeUnchanged || obs.Observations != 2 {
		t.Fatalf("unchanged 观测 = %+v", obs)
	}
	// 仅 LastSeen/Observations 变化被延迟，磁盘仍是上一次持久化的快照。
	if got := readBaselineFileForTest(t, dir).Tools[0]; got.Observations != 1 || !got.LastSeen.Equal(t0) {
		t.Fatalf("未变化观测不应逐条写盘: %+v", got)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := readBaselineFileForTest(t, dir).Tools[0]; got.Observations != 2 || !got.LastSeen.Equal(t1) {
		t.Fatalf("Flush 后计数/时间未更新: %+v", got)
	}

	t2 := t0.Add(2 * time.Minute)
	obs, err = b.Observe(key, "hash-b", false, 20, boolValue(false), t2)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Change != MCPToolChangeChanged || obs.PrevHash != "hash-a" || obs.Hash != "hash-b" ||
		obs.Observations != 3 || obs.Changes != 1 || obs.FirstSeen {
		t.Fatalf("changed 观测 = %+v", obs)
	}
	got := readBaselineFileForTest(t, dir).Tools[0]
	if got.Hash != "hash-b" || got.Observations != 3 || got.Changes != 1 ||
		!got.FirstSeen.Equal(t0) || !got.LastChanged.Equal(t2) || got.DescriptionBytes != 20 {
		t.Fatalf("hash 变化未即时持久化: %+v", got)
	}

	t3 := t0.Add(3 * time.Minute)
	obs, err = b.Observe(key, "hash-b", true, 20, boolValue(false), t3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Change != MCPToolChangeUnchanged || obs.Observations != 4 || obs.Changes != 1 {
		t.Fatalf("truncated 变化观测 = %+v", obs)
	}
	got = readBaselineFileForTest(t, dir).Tools[0]
	if !got.Truncated || got.Observations != 4 || !got.LastSeen.Equal(t3) || !got.LastChanged.Equal(t2) {
		t.Fatalf("truncated 变化未即时持久化: %+v", got)
	}

	t4 := t0.Add(4 * time.Minute)
	obs, err = b.Observe(key, "hash-b", true, 20, boolValue(true), t4)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Change != MCPToolChangeUnchanged || obs.Observations != 5 || obs.Changes != 1 {
		t.Fatalf("deferred 变化观测 = %+v", obs)
	}
	got = readBaselineFileForTest(t, dir).Tools[0]
	if got.IsDeferred == nil || !*got.IsDeferred || got.Observations != 5 || !got.LastSeen.Equal(t4) || !got.LastChanged.Equal(t2) {
		t.Fatalf("is_deferred 变化未即时持久化: %+v", got)
	}
}

func TestBaselineSaveFailureKeepsStateAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		fail := true
		calls := 0
		b.writeFile = func(data []byte) error {
			calls++
			if fail {
				return errors.New("disk temporarily unavailable")
			}
			return writeBaselineFile(dir, data)
		}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

		obs, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0)
		if err == nil {
			t.Fatal("保存失败应返回错误")
		}
		if obs.Change != MCPToolChangeAdded || !obs.FirstSeen || obs.Observations != 1 {
			t.Fatalf("保存失败时仍应返回观测结果: %+v", obs)
		}
		if calls != 1 {
			t.Fatalf("首次保存调用次数 = %d", calls)
		}

		// 下一次观测触发重试，内存中的 added 记录不丢失。
		fail = false
		t1 := t0.Add(time.Minute)
		obs, err = b.Observe(key, "hash-a", false, 10, boolValue(false), t1)
		if err != nil {
			t.Fatalf("重试保存失败: %v", err)
		}
		if obs.Change != MCPToolChangeUnchanged || obs.Observations != 2 || obs.Changes != 0 {
			t.Fatalf("重试后的观测结果 = %+v", obs)
		}
		if calls != 2 {
			t.Fatalf("重试调用次数 = %d，期望 2", calls)
		}
		got := readBaselineFileForTest(t, dir).Tools[0]
		if got.Hash != "hash-a" || got.Observations != 2 || got.Changes != 0 ||
			!got.FirstSeen.Equal(t0) || !got.LastSeen.Equal(t1) {
			t.Fatalf("重试后落盘内容错误: %+v", got)
		}

		// changed 保存失败后，旧文件保持完整，Flush 可再次重试并写出变更证据。
		fail = true
		t2 := t0.Add(2 * time.Minute)
		obs, err = b.Observe(key, "hash-b", false, 20, boolValue(false), t2)
		if err == nil {
			t.Fatal("changed 保存失败应返回错误")
		}
		if obs.Change != MCPToolChangeChanged || obs.PrevHash != "hash-a" || obs.Changes != 1 {
			t.Fatalf("changed 保存失败仍应返回变化证据: %+v", obs)
		}
		if got := readBaselineFileForTest(t, dir).Tools[0]; got.Hash != "hash-a" || got.Observations != 2 {
			t.Fatalf("保存失败不应破坏旧文件: %+v", got)
		}
		fail = false
		if err := b.Flush(); err != nil {
			t.Fatalf("Flush 重试失败: %v", err)
		}
		got = readBaselineFileForTest(t, dir).Tools[0]
		if got.Hash != "hash-b" || got.Observations != 3 || got.Changes != 1 || !got.LastChanged.Equal(t2) {
			t.Fatalf("Flush 重试后变更未持久化: %+v", got)
		}
	})
}

func TestBaselineCloseFlushesPendingObservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 5; i++ {
			if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		if got := readBaselineFileForTest(t, dir).Tools[0]; got.Observations != 1 {
			t.Fatalf("未到阈值前不应立即写盘: %+v", got)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		got := readBaselineFileForTest(t, dir).Tools[0]
		if got.Observations != 6 || !got.LastSeen.Equal(t0.Add(5*time.Second)) {
			t.Fatalf("Close 未刷写未落盘观测: %+v", got)
		}
		if err := b.Close(); err != nil {
			t.Fatalf("重复 Close 应幂等: %v", err)
		}
	})
}

func TestBaselineDeferredObservationsFlushOnInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if got := readBaselineFileForTest(t, dir).Tools[0]; got.Observations != 1 {
			t.Fatalf("延迟刷写前磁盘 observations = %d，期望 1", got.Observations)
		}
		time.Sleep(baselineObservationFlushInterval + 100*time.Millisecond)
		synctest.Wait()
		got := readBaselineFileForTest(t, dir).Tools[0]
		if got.Observations != 2 || !got.LastSeen.Equal(t0.Add(time.Second)) {
			t.Fatalf("到达刷写间隔后未持久化观测: %+v", got)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBaselineRegistryReusesInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		first := NewMCPToolBaseline(dir)
		second := NewMCPToolBaseline(dir)
		if first != second {
			t.Fatal("同一 stateDir 应复用同一基线实例")
		}
		t.Cleanup(func() { _ = CloseMCPToolBaseline(dir) })
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		if _, err := first.Observe(key, "hash-a", false, 10, boolValue(false), t0); err != nil {
			t.Fatal(err)
		}
		if _, err := first.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := FlushMCPToolBaseline(dir); err != nil {
			t.Fatal(err)
		}
		got := readBaselineFileForTest(t, dir).Tools[0]
		if got.Observations != 2 {
			t.Fatalf("FlushMCPToolBaseline 后 observations = %d，期望 2", got.Observations)
		}
		if err := CloseMCPToolBaseline(dir); err != nil {
			t.Fatal(err)
		}
		if NewMCPToolBaseline(dir) == first {
			t.Fatal("关闭后应释放缓存实例")
		}
		_ = CloseMCPToolBaseline(dir)
	})
}
