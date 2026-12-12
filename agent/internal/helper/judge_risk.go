package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// judgmentRiskMu serializes the per-user session risk file.
var judgmentRiskMu sync.Mutex

// judgmentRiskMaxFileBytes caps the on-disk risk file so a user with many
// sessions cannot grow it without bound.
const judgmentRiskMaxFileBytes int64 = 256 << 10

const (
	judgmentRiskDefaultMaxSessions = 512
	judgmentRiskDefaultTTL         = 24 * time.Hour
)

// judgmentRiskEntry carries the score and when it was last raised. It is
// stored as an object; the legacy bare-integer format is accepted on read.
type judgmentRiskEntry struct {
	Score     int       `json:"score"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UnmarshalJSON 兼容历史格式 {"scores":{"sid":90}}；无时间戳条目按「现在」
// 解释，随 TTL 自然过期。
func (e *judgmentRiskEntry) UnmarshalJSON(b []byte) error {
	var score int
	if err := json.Unmarshal(b, &score); err == nil {
		e.Score = score
		e.UpdatedAt = time.Now().UTC()
		return nil
	}
	type plain judgmentRiskEntry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = judgmentRiskEntry(p)
	return nil
}

type judgmentRiskState struct {
	Scores map[string]judgmentRiskEntry `json:"scores"`
}

// judgmentRiskLimits is passed through helper.Options; zero fields fall back
// to the documented defaults.
type judgmentRiskLimits struct {
	MaxSessions int
	TTL         time.Duration
}

func (l judgmentRiskLimits) normalized() judgmentRiskLimits {
	if l.MaxSessions <= 0 {
		l.MaxSessions = judgmentRiskDefaultMaxSessions
	}
	if l.TTL <= 0 {
		l.TTL = judgmentRiskDefaultTTL
	}
	return l
}

// riskLimits maps helper.Options onto the risk storage limits.
func riskLimits(opts Options) judgmentRiskLimits {
	return judgmentRiskLimits{MaxSessions: opts.RiskMaxSessions, TTL: opts.RiskTTL}
}

func judgmentRiskPath(home string) string {
	return filepath.Join(home, ".axivow", "judgment-risk.json")
}

// loadJudgmentRisk returns the live scores, dropping entries older than
// limits.TTL. A missing or unreadable file yields an empty map.
func loadJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits) map[string]int {
	limits = limits.normalized()
	data, err := os.ReadFile(judgmentRiskPath(home))
	if err != nil {
		return map[string]int{}
	}
	var state judgmentRiskState
	if json.Unmarshal(data, &state) != nil || state.Scores == nil {
		return map[string]int{}
	}
	out := make(map[string]int, len(state.Scores))
	for id, entry := range state.Scores {
		if entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		out[id] = entry.Score
	}
	return out
}

// saveJudgmentRisk atomically rewrites the risk file, pruning expired and
// lowest-scoring sessions down to limits.MaxSessions and the file-size cap.
// Unchanged scores keep their original UpdatedAt so an old session can expire
// instead of being refreshed by every unrelated judgment.
func saveJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits, scores map[string]int) {
	limits = limits.normalized()
	path := judgmentRiskPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	previous := map[string]judgmentRiskEntry{}
	if data, err := os.ReadFile(path); err == nil {
		var state judgmentRiskState
		if json.Unmarshal(data, &state) == nil {
			previous = state.Scores
		}
	}
	type ranked struct {
		id    string
		entry judgmentRiskEntry
	}
	rankedScores := make([]ranked, 0, len(scores))
	for id, score := range scores {
		entry := judgmentRiskEntry{Score: score, UpdatedAt: now}
		if old, ok := previous[id]; ok && old.Score == score {
			entry.UpdatedAt = old.UpdatedAt
		}
		if entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		rankedScores = append(rankedScores, ranked{id: id, entry: entry})
	}
	sort.Slice(rankedScores, func(i, j int) bool {
		if rankedScores[i].entry.Score != rankedScores[j].entry.Score {
			return rankedScores[i].entry.Score > rankedScores[j].entry.Score
		}
		return rankedScores[i].entry.UpdatedAt.After(rankedScores[j].entry.UpdatedAt)
	})
	state := judgmentRiskState{Scores: map[string]judgmentRiskEntry{}}
	var size int64
	for _, it := range rankedScores {
		if len(state.Scores) >= limits.MaxSessions {
			break
		}
		state.Scores[it.id] = it.entry
		b, _ := json.Marshal(it.entry)
		size += int64(len(it.id)) + int64(len(b)) + 8
		if size > judgmentRiskMaxFileBytes {
			delete(state.Scores, it.id)
			break
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".judgment-risk-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	if tmp.Chmod(0o600) != nil || writeAll(tmp, data) != nil || tmp.Close() != nil {
		return
	}
	_ = os.Rename(name, path)
}

func writeAll(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}
