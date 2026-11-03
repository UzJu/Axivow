package matrix

import (
	"encoding/json"
	"fmt"
	"os"
)

// Lock 记录测试矩阵中具体版本已解析的制品信息，用于复现与缓存。
type Lock struct {
	Schema  string      `json:"schema"`
	Entries []LockEntry `json:"entries"`
}

// LockEntry 是一个产品版本的下载锁定记录。
type LockEntry struct {
	Product   string `json:"product"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	FetchedAt string `json:"fetched_at"`
}

// LoadLock 读取 lock 文件；文件不存在或 JSON 格式错误会返回带上下文的错误。
func LoadLock(path string) (*Lock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 lock 文件 %s: %w", path, err)
	}

	var lock Lock
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("解析 lock 文件 %s: %w", path, err)
	}
	return &lock, nil
}

// Lookup 按产品与版本查找第一条 lock 记录。
func (l *Lock) Lookup(product, version string) (LockEntry, bool) {
	for _, entry := range l.Entries {
		if entry.Product == product && entry.Version == version {
			return entry, true
		}
	}
	return LockEntry{}, false
}
