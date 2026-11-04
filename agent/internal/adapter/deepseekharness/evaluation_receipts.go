package deepseekharness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// 评估回执解决“helper 已执行规则但响应丢失、插件回退 CLI 再评估一次”的
// 重复累计问题。回执按 (event_id, 输入摘要) 记录首次有效评估的决策、命中与
// 覆盖，重投时直接复用，不再读写规则状态。
//
// 回执只保存决策元数据，不保存事件正文、字段值或原始载荷。
const (
	receiptDirName        = "dsh-eval-receipts"
	receiptMaxEntries     = 4096
	receiptRetention      = 24 * time.Hour
	receiptLockTimeout    = 2 * time.Second
	receiptLockSuffix     = ".lock"
	receiptSchemaVersion  = 1
	receiptDigestDomain   = "axivow.deepseek-harness.receipt/v1\x00"
	receiptUnavailableMsg = "评估回执不可用，重投可能重复执行规则"
)

// evaluationReceipt 是一次同步评估的持久结论。Findings/Coverage 用于重投时
// 生成与首次相同的决策记录；两者只含规则 ID、原因与字段路径。
type evaluationReceipt struct {
	SchemaVersion int                  `json:"schema_version"`
	EventID       string               `json:"event_id"`
	Digest        string               `json:"digest"`
	PolicyVersion string               `json:"policy_version"`
	Decision      runtime.Decision     `json:"decision"`
	Findings      []rulepack.Finding   `json:"findings,omitempty"`
	Coverage      []runtime.FieldCoverage `json:"coverage,omitempty"`
	CreatedAt     time.Time            `json:"created_at"`
}

// receiptDigest 对原信封字节做摘要。插件保证 helper 与 CLI 回退发送同一份
// 信封文本，因此摘要一致；任何字段被改动都会产生不同摘要，从而拒绝复用。
func receiptDigest(data []byte) string {
	sum := sha256.Sum256(append([]byte(receiptDigestDomain), data...))
	return hex.EncodeToString(sum[:])
}

// receiptDir 返回 spool 同目录下的回执目录；spool 不可用时返回空（关闭回执）。
func receiptDir(spoolPath string) string {
	if strings.TrimSpace(spoolPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(spoolPath), receiptDirName)
}

// receiptFileName 只接受安全的事件 ID 字符；v2 事件 ID 是 UUID，其他形态
// 一律视为不可用，避免把不可信字符串拼进路径。
func receiptFileName(eventID string) (string, bool) {
	if eventID == "" || len(eventID) > 128 {
		return "", false
	}
	for _, r := range eventID {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return "", false
		}
	}
	if strings.HasPrefix(eventID, ".") {
		return "", false
	}
	return eventID + ".json", true
}

func receiptPath(dir, eventID string) (string, bool) {
	if dir == "" {
		return "", false
	}
	name, ok := receiptFileName(eventID)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, name), true
}

// loadReceipt 读取一条回执。文件不存在返回 (nil, nil)；损坏返回错误，调用方
// 记录 replay_unknown，不把它当作全新事件。
func loadReceipt(dir, eventID string) (*evaluationReceipt, error) {
	path, ok := receiptPath(dir, eventID)
	if !ok {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt evaluationReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return nil, err
	}
	if receipt.SchemaVersion != receiptSchemaVersion || receipt.EventID != eventID {
		return nil, errors.New("回执身份不一致")
	}
	return &receipt, nil
}

// storeReceipt 原子写入一条回执，并在写入后按保留期与条数上限清理目录。
func storeReceipt(dir string, receipt evaluationReceipt) error {
	path, ok := receiptPath(dir, receipt.EventID)
	if !ok {
		return errors.New("事件 ID 不能作为回执文件名")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".receipt-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	pruneReceipts(dir, time.Now())
	return nil
}

// pruneReceipts 把目录限制在 receiptMaxEntries 内并删除过期回执。清理失败
// 不影响本次决策；目录上限本身保证不会无限增长。
func pruneReceipts(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type candidate struct {
		path    string
		modTime time.Time
	}
	items := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > receiptRetention {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
			continue
		}
		items = append(items, candidate{path: filepath.Join(dir, entry.Name()), modTime: info.ModTime()})
	}
	if len(items) <= receiptMaxEntries {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].modTime.Before(items[j].modTime) })
	for _, item := range items[:len(items)-receiptMaxEntries] {
		_ = os.Remove(item.path)
	}
}

// acquireReceiptLock 串行化“查回执-评估-写回执”。helper 与 CLI 回退是两个
// 进程，仅靠单进程互斥无法阻止同一事件被同时评估。锁复用 rulepack 的
// O_EXCL 实现语义：超时返回错误，调用方记录 replay_unknown。
func acquireReceiptLock(dir, eventID string) (func(), error) {
	if dir == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// 每个事件身份一把锁：不同事件互不阻塞，只有同一信封的重投需要串行。
	path := filepath.Join(dir, "lock-"+shortHash(eventID)+receiptLockSuffix)
	deadline := time.Now().Add(receiptLockTimeout)
	staleRemovals := 0
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > 30*time.Second && staleRemovals < 3 {
			staleRemovals++
			if removeErr := os.Remove(path); removeErr == nil {
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, errors.New("回执锁超时")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
