package helper

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 旧格式（分数为裸整数）必须可读，并按「现在」解释时间戳。
func TestJudgmentRiskLegacyIntFormatLoads(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".axivow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(judgmentRiskPath(home), []byte(`{"scores":{"s-1":90}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadJudgmentRisk(home, time.Now().UTC(), judgmentRiskLimits{MaxSessions: 512, TTL: 24 * time.Hour})
	if got["s-1"] != 90 {
		t.Fatalf("旧格式未兼容: %+v", got)
	}
}

// 超量保存时保留最高分条目，低分条目被淘汰。
func TestJudgmentRiskPrunesLowestScores(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	scores := map[string]int{}
	for i := 0; i < 100; i++ {
		scores[fmt.Sprintf("s-%03d", i)] = i
	}
	saveJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 32, TTL: 24 * time.Hour}, scores)
	loaded := loadJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 32, TTL: 24 * time.Hour})
	if len(loaded) > 32 {
		t.Fatalf("剩余 %d 条，超过 32", len(loaded))
	}
	if loaded["s-099"] != 99 {
		t.Fatalf("最高分条目丢失: %+v", loaded)
	}
	if _, ok := loaded["s-000"]; ok {
		t.Fatalf("最低分条目未被淘汰")
	}
}

// 过期条目在读取时被丢弃，新鲜条目保留。
func TestJudgmentRiskExpiredEntriesDropped(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	if err := os.MkdirAll(filepath.Join(home, ".axivow"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-25 * time.Hour).Format(time.RFC3339)
	body := fmt.Sprintf(`{"scores":{"old":{"score":50,"updated_at":%q},"new":{"score":5,"updated_at":%q}}}`, old, now.Format(time.RFC3339))
	if err := os.WriteFile(judgmentRiskPath(home), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 512, TTL: 24 * time.Hour})
	if _, ok := got["old"]; ok {
		t.Fatalf("过期条目未删除")
	}
	if got["new"] != 5 {
		t.Fatalf("新鲜条目=%d", got["new"])
	}
}

// 分数未变化时不刷新 UpdatedAt，让旧会话能够自然过期。
func TestJudgmentRiskKeepsUpdatedAtWhenScoreUnchanged(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	limits := judgmentRiskLimits{MaxSessions: 512, TTL: 24 * time.Hour}
	saveJudgmentRisk(home, now, limits, map[string]int{"s": 10})
	saveJudgmentRisk(home, now.Add(25*time.Hour), limits, map[string]int{"s": 10})
	// 25 小时后分数没变：条目仍按首次写入时间过期，不应被刷新。
	if got := loadJudgmentRisk(home, now.Add(25*time.Hour), limits); len(got) != 0 {
		t.Fatalf("未变化的条目被刷新: %+v", got)
	}
}

// 文件大小必须受 judgmentRiskMaxFileBytes 约束。
func TestJudgmentRiskFileSizeBounded(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	scores := map[string]int{}
	for i := 0; i < 4000; i++ {
		scores[fmt.Sprintf("session-%04d-%s", i, strings.Repeat("x", 64))] = i
	}
	saveJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 4096, TTL: 24 * time.Hour}, scores)
	info, err := os.Stat(judgmentRiskPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > judgmentRiskMaxFileBytes {
		t.Fatalf("文件 %d 字节，超过 %d", info.Size(), judgmentRiskMaxFileBytes)
	}
}

func TestJudgmentRiskLimitsNormalized(t *testing.T) {
	got := judgmentRiskLimits{}.normalized()
	if got.MaxSessions != judgmentRiskDefaultMaxSessions || got.TTL != judgmentRiskDefaultTTL {
		t.Fatalf("limits=%+v", got)
	}
}
