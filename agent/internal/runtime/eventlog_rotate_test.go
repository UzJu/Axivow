package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAppendEventRecordRotatesAtSegmentLimit 断言写者在活动段超过段上限时
// 自行轮转，daemon 不在线也成立。
func TestAppendEventRecordRotatesAtSegmentLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	const segmentMax = int64(64 << 10)
	rec := EventRecord{
		EventID: strings.Repeat("a", 128), NativeEventName: "x", ObservedAt: time.Now().UTC(),
	}
	for i := 0; i < 2000; i++ {
		if err := appendEventRecord(path, rec, segmentMax); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	for _, p := range EventSegmentPaths(path) {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.Size() > 2*segmentMax {
			t.Fatalf("%s 大小 %d 超过 2×段上限 %d", p, info.Size(), segmentMax)
		}
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("应至少轮转过一次: %v", err)
	}
}

// TestAppendOnlyWriterStaysBoundedWhileDaemonDown 断言只写不读时总字节不超过
// 两段上限 + 两条记录。
func TestAppendOnlyWriterStaysBoundedWhileDaemonDown(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	const segmentMax = int64(128 << 10)
	rec := EventRecord{EventID: "e", NativeEventName: "x", ObservedAt: time.Now().UTC()}
	for i := 0; i < 5000; i++ {
		if err := appendEventRecord(path, rec, segmentMax); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	for _, p := range EventSegmentPaths(path) {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	if total > 2*segmentMax+2*maxEventLineBytes {
		t.Fatalf("daemon 停机期间总字节 %d 超过上限", total)
	}
}

// TestRotationKeepsWholeLines 断言轮转边界只落在记录边界，两个段都只含完整
// JSON 行。
func TestRotationKeepsWholeLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	pad := strings.Repeat("p", 200)
	for i := 0; i < 500; i++ {
		rec := EventRecord{
			EventID: fmt.Sprintf("e-%03d", i), NativeEventName: "x",
			Fields: map[string]any{"pad": pad}, ObservedAt: time.Now().UTC(),
		}
		if err := appendEventRecord(path, rec, 8<<10); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range EventSegmentPaths(path) {
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatalf("读取 %s: %v", p, err)
		}
		if len(data) == 0 {
			continue
		}
		if data[len(data)-1] != '\n' {
			t.Fatalf("%s 以半行结尾", p)
		}
		for _, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
			var rec EventRecord
			if err := json.Unmarshal(line, &rec); err != nil {
				t.Fatalf("%s 含不完整行: %v", p, err)
			}
		}
	}
}

func TestReadEventRecordsWindowSkipsOldBytesAndKeepsOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	rec := EventRecord{EventID: "e", NativeEventName: "x", ObservedAt: time.Now().UTC()}
	for i := 0; i < 4000; i++ {
		rec.EventID = fmt.Sprintf("e-%04d", i)
		if err := appendEventRecord(path, rec, 1<<30); err != nil {
			t.Fatal(err)
		}
	}
	recs, next, skipped, err := ReadEventRecordsWindow(path, 0, 16<<10)
	if err != nil {
		t.Fatal(err)
	}
	if skipped <= 0 || len(recs) == 0 || next <= skipped {
		t.Fatalf("skipped=%d records=%d next=%d", skipped, len(recs), next)
	}
	for i := 1; i < len(recs); i++ {
		if recs[i-1].EventID >= recs[i].EventID {
			t.Fatalf("记录顺序错乱: %s >= %s", recs[i-1].EventID, recs[i].EventID)
		}
	}
}

func TestReadEventRecordsDoesNotConsumeTrailingPartialLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, []byte("{}\n{\"event_id\":\"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, next, stats, err := ReadEventRecordsWindowStats(path, 0, 0)
	if err != nil || len(recs) != 1 {
		t.Fatalf("recs=%d err=%v", len(recs), err)
	}
	if next != 3 {
		t.Fatalf("next=%d，应停在完整行末尾（3）", next)
	}
	// 宽限期内的残行留给下一次读取，既不能消费，也不能算作缺口。
	if !stats.Empty() || stats.StalePartialBytes != 0 || stats.MalformedLines != 0 || stats.OversizeLines != 0 {
		t.Fatalf("未完成残行不应计入缺口: %+v", stats)
	}
}

func TestStalePartialLineIsSkippedForOldSegment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, []byte("{}\n{\"event_id\":\"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	recs, next, stats, err := ReadEventRecordsWindowStats(path, 0, 0)
	halfBytes := int64(len("{\"event_id\":\"half"))
	if err != nil || len(recs) != 1 || stats.StalePartialBytes != halfBytes {
		t.Fatalf("stale partial 应被跳过并分类计数: recs=%d next=%d stats=%+v err=%v", len(recs), next, stats, err)
	}
	if stats.SkippedBytes() != halfBytes {
		t.Fatalf("SkippedBytes = %d，期望 %d", stats.SkippedBytes(), halfBytes)
	}
	if next != int64(len("{}\n{\"event_id\":\"half")) {
		t.Fatalf("过期残行应被消费到文件末尾，next=%d", next)
	}
}

// TestReadCountsOversizeLineAsGap 断言超长行仍被消费，但按行与字节计入缺口。
func TestReadCountsOversizeLineAsGap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	oversize := strings.Repeat("x", maxEventLineBytes+2)
	good := `{"event_id":"e-1","native_event_name":"x"}`
	content := oversize + "\n" + good + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, next, stats, err := ReadEventRecordsWindowStats(path, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].EventID != "e-1" {
		t.Fatalf("超长行之后的有效记录应可读: %+v", recs)
	}
	if stats.OversizeLines != 1 || stats.OversizeBytes != int64(len(oversize)+1) {
		t.Fatalf("超长行计数错误: %+v", stats)
	}
	if stats.MalformedLines != 0 || stats.WindowSkippedBytes != 0 {
		t.Fatalf("不应误计其他类别: %+v", stats)
	}
	if stats.SkippedBytes() != int64(len(oversize)+1) {
		t.Fatalf("SkippedBytes = %d", stats.SkippedBytes())
	}
	if next != int64(len(content)) {
		t.Fatalf("next=%d，应消费到文件末尾 %d", next, len(content))
	}
	// 兼容入口：旧的四返回值签名把全部类别合并为 skipped。
	_, _, skipped, err := ReadEventRecordsWindow(path, 0, 0)
	if err != nil || skipped != stats.SkippedBytes() {
		t.Fatalf("ReadEventRecordsWindow skipped=%d err=%v", skipped, err)
	}
}

// TestReadCountsMalformedLineAsGap 断言坏 JSON 行不再静默消费。
func TestReadCountsMalformedLineAsGap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := "not-json\n{\"event_id\":\"e-2\",\"native_event_name\":\"x\"}\n\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, next, stats, err := ReadEventRecordsWindowStats(path, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].EventID != "e-2" {
		t.Fatalf("坏行之后的有效记录应可读: %+v", recs)
	}
	if stats.MalformedLines != 1 || stats.MalformedBytes != int64(len("not-json\n")) {
		t.Fatalf("坏 JSON 行计数错误: %+v", stats)
	}
	if stats.OversizeLines != 0 || stats.WindowSkippedBytes != 0 || stats.StalePartialBytes != 0 {
		t.Fatalf("不应误计其他类别: %+v", stats)
	}
	// 空行不含数据，不计缺口。
	if next != int64(len(content)) {
		t.Fatalf("next=%d，应消费到文件末尾 %d", next, len(content))
	}
}

// TestRotationReportsDroppedPreviousSegment 断言轮转替换上一段时，如果它仍
// 含字节，必须写 event_segment_dropped 覆盖缺口（带被删字节数、不带正文）。
func TestRotationReportsDroppedPreviousSegment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	prevData := bytes.Repeat([]byte("p"), 777)
	if err := os.WriteFile(path+eventSegmentSuffix, prevData, 0o600); err != nil {
		t.Fatal(err)
	}
	const segmentMax = int64(512)
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), int(segmentMax)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := EventRecord{EventID: "e-new", NativeEventName: "x", ObservedAt: time.Now().UTC()}
	if err := appendEventRecord(path, rec, segmentMax); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	if len(lines) < 2 {
		t.Fatalf("轮转后活动段应包含缺口与记录，实际 %d 行", len(lines))
	}
	var gap EventRecord
	if err := json.Unmarshal(lines[0], &gap); err != nil {
		t.Fatalf("首行不是缺口记录: %v", err)
	}
	if gap.NativeEventName != CoverageGapEventName || gap.Fields["reason"] != "event_segment_dropped" {
		t.Fatalf("缺口记录错误: %+v", gap)
	}
	discarded, _ := gap.Fields["bytes_discarded"].(float64)
	if int64(discarded) != int64(len(prevData)) {
		t.Fatalf("bytes_discarded=%v，期望 %d", gap.Fields["bytes_discarded"], len(prevData))
	}
	// 新上一段确实是被替换的旧活动段。
	info, err := os.Stat(path + eventSegmentSuffix)
	if err != nil || info.Size() <= segmentMax {
		t.Fatalf("上一段未按预期轮转: %v size=%d", err, info.Size())
	}
}

// TestTruncateEventFileFullyReadUsesLockFile 断言回收使用独立锁文件。
func TestTruncateEventFileFullyReadUsesLockFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	ok, err := TruncateEventFileFullyRead(path, 1024, 4096)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if info, _ := os.Stat(path); info.Size() != 0 {
		t.Fatalf("size=%d", info.Size())
	}
	if _, err := os.Stat(eventLockPath(path)); err != nil {
		t.Fatalf("应使用独立锁文件: %v", err)
	}
}

func TestDeleteEventSegmentIfFullyRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	segment := path + ".1"
	if err := os.WriteFile(segment, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := DeleteEventSegmentIfFullyRead(segment, 2)
	if err != nil || removed {
		t.Fatalf("未读完不得删除: removed=%v err=%v", removed, err)
	}
	removed, err = DeleteEventSegmentIfFullyRead(segment, 3)
	if err != nil || !removed {
		t.Fatalf("读完后应删除: removed=%v err=%v", removed, err)
	}
	if _, err := os.Stat(segment); !os.IsNotExist(err) {
		t.Fatalf("段仍存在: %v", err)
	}
}

// TestConcurrentRotationNeverYieldsTornRecords 断言写者轮转与读者并发时不产生
// 解析失败之外的破坏：读到的记录始终完整，且进程不死锁。
func TestConcurrentRotationNeverYieldsTornRecords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	const segmentMax = int64(4 << 10)
	pad := strings.Repeat("p", 200)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 600; i++ {
			rec := EventRecord{
				EventID: fmt.Sprintf("e-%03d", i), NativeEventName: "x",
				Fields: map[string]any{"pad": pad}, ObservedAt: time.Now().UTC(),
			}
			if err := appendEventRecord(path, rec, segmentMax); err != nil {
				t.Errorf("append %d: %v", i, err)
				return
			}
		}
	}()
	offsets := map[string]int64{}
	var read int
	var readErr error
	for i := 0; i < 100; i++ {
		for _, p := range EventSegmentPaths(path) {
			recs, next, _, err := ReadEventRecordsWindow(p, offsets[p], 1<<20)
			if err != nil {
				readErr = fmt.Errorf("读取 %s: %w", p, err)
				break
			}
			offsets[p] = next
			for _, rec := range recs {
				if rec.EventID == "" || rec.NativeEventName == "" {
					readErr = fmt.Errorf("读到撕裂缝记录: %+v", rec)
					break
				}
				read++
			}
			if readErr != nil {
				break
			}
		}
		if readErr != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	wg.Wait()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if read == 0 {
		t.Fatal("并发轮转期间应读到至少一条记录")
	}
}
