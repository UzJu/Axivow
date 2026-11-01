// Cursor Hook 运行证据文件。
//
// cursor-integration.json 由安装者写入（守护进程可能以 root 运行，普通用户的
// Hook 进程可能无权改写它）。为了让“已收到首个 hook 事件”的状态不依赖状态文件
// 写入权限，HandleHook 还会在事件 spool 同目录写一份 hook 用户可写的证据文件；
// 能力上报优先读状态文件，缺失时回退到该证据。
package cursor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// hookEvidenceFileName 与 spool 同目录，权限 0644，不含密钥。
const hookEvidenceFileName = "cursor-hook-evidence.json"

// hookEvidence 是证据文件的内容。
type hookEvidence struct {
	LastHookEventAt time.Time `json:"last_hook_event_at"`
}

// EvidencePathFor 返回事件 spool 同目录的证据文件路径；spoolPath 为空时返回空串。
func EvidencePathFor(spoolPath string) string {
	if spoolPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(spoolPath), hookEvidenceFileName)
}

// ReadHookEvidence 读取证据时间戳。文件缺失返回 (nil, nil)；损坏内容返回错误，
// 由能力上报按“无证据”处理。
func ReadHookEvidence(path string) (*time.Time, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var evidence hookEvidence
	if err := json.Unmarshal(data, &evidence); err != nil {
		return nil, fmt.Errorf("解析 Cursor hook 运行证据 %q: %w", path, err)
	}
	if evidence.LastHookEventAt.IsZero() {
		return nil, nil
	}
	at := evidence.LastHookEventAt
	return &at, nil
}

// RecordHookEvidence 在文件锁内更新证据时间戳；同一分钟内不重复落盘，避免每个
// Hook 事件都写文件。写入走临时文件 + 原子替换，权限固定 0644。
func RecordHookEvidence(path string, now time.Time) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	release, err := acquireFileLock(path + ".lock")
	if err != nil {
		return err
	}
	defer release()
	if previous, readErr := ReadHookEvidence(path); readErr == nil && previous != nil &&
		now.Sub(*previous) < hookEventEvidenceInterval {
		return nil
	}
	return writeHookEvidence(path, now)
}

// writeHookEvidence 执行实际写入；调用方必须已持有证据文件锁。
func writeHookEvidence(path string, now time.Time) error {
	data, err := json.Marshal(hookEvidence{LastHookEventAt: now.UTC()})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".cursor-hook-evidence-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
