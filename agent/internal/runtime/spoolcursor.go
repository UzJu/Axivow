package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// reclaimCursorDirName 是守护进程写入、per-user helper 读取的回收游标目录。
// 目录位于机器 state 下（root 可写），不在用户 home，因此不受
// ProtectHome=read-only 影响。
const reclaimCursorDirName = "spool-cursors"

// reclaimCursor 是守护进程已成功转存的用户 spool 位置。helper 只删除
// 「游标覆盖整个文件」的 .1 段；活动段交给写者轮转，避免截断与并发追加竞争。
type reclaimCursor struct {
	PathHash        string    `json:"path_hash"`
	Size            int64     `json:"size"`
	Offset          int64     `json:"offset"`
	Dev             uint64    `json:"dev,omitempty"`
	Ino             uint64    `json:"ino,omitempty"`
	HasIdentity     bool      `json:"has_identity,omitempty"`
	ModTimeUnixNano int64     `json:"mod_time_unix_nano,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Offset 返回游标已消费到的字节位置。
func (c EventCursor) Offset() int64 { return c.offset }

// Size 返回读取时文件的大小；并发追加不会进入本次快照。
func (c EventCursor) Size() int64 {
	if c.info == nil {
		return 0
	}
	return c.info.Size()
}

// SameFile 判断游标是否仍绑定到给定文件身份。
func (c EventCursor) SameFile(info os.FileInfo) bool {
	return c.info != nil && info != nil && os.SameFile(c.info, info)
}

// Identity 返回游标绑定文件的设备号与 inode；平台不支持时 ok=false。
func (c EventCursor) Identity() (dev, ino uint64, ok bool) {
	return spoolFileIdentity(c.info)
}

func spoolPathHash(path string) string {
	normalized := filepath.Clean(path)
	if os.PathSeparator == '\\' {
		// Windows 路径大小写不敏感；daemon 的 glob 与用户配置可能拼写不同。
		normalized = strings.ToLower(normalized)
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:16])
}

func reclaimCursorPath(stateDir, spoolPath string) string {
	return filepath.Join(stateDir, reclaimCursorDirName, spoolPathHash(spoolPath)+".json")
}

// WriteReclaimCursor 原子写入用户 spool 的已消费位置。调用方必须在事件
// 已持久化到上传队列之后调用；游标只含路径哈希、偏移和文件身份，不含事件内容。
func WriteReclaimCursor(stateDir, spoolPath string, cursor EventCursor) error {
	if stateDir == "" || spoolPath == "" || cursor.info == nil {
		return nil
	}
	dev, ino, hasIdentity := cursor.Identity()
	cur := reclaimCursor{
		PathHash:        spoolPathHash(spoolPath),
		Size:            cursor.Size(),
		Offset:          cursor.Offset(),
		Dev:             dev,
		Ino:             ino,
		HasIdentity:     hasIdentity,
		ModTimeUnixNano: cursor.info.ModTime().UnixNano(),
		UpdatedAt:       time.Now().UTC(),
	}
	data, err := json.Marshal(cur)
	if err != nil {
		return fmt.Errorf("编码回收游标: %w", err)
	}
	dir := filepath.Join(stateDir, reclaimCursorDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建回收游标目录: %w", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return fmt.Errorf("设置回收游标目录权限: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".cursor-*.tmp")
	if err != nil {
		return fmt.Errorf("创建回收游标临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置回收游标权限: %w", err)
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入回收游标: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步回收游标: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭回收游标: %w", err)
	}
	if err := os.Rename(tmpName, reclaimCursorPath(stateDir, spoolPath)); err != nil {
		return fmt.Errorf("替换回收游标: %w", err)
	}
	return nil
}

func readReclaimCursor(stateDir, spoolPath string) (*reclaimCursor, error) {
	data, err := os.ReadFile(reclaimCursorPath(stateDir, spoolPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cur reclaimCursor
	if err := json.Unmarshal(data, &cur); err != nil {
		return nil, fmt.Errorf("解析回收游标: %w", err)
	}
	if cur.PathHash != spoolPathHash(spoolPath) {
		return nil, errors.New("回收游标路径哈希不匹配")
	}
	return &cur, nil
}

// RemoveReclaimCursor 删除已不存在的 spool 段的游标。守护进程在路径消失后
// 调用，避免 helper 每个轮询周期都为已删除的 .1 段加锁。
func RemoveReclaimCursor(stateDir, spoolPath string) error {
	if stateDir == "" || spoolPath == "" {
		return nil
	}
	err := os.Remove(reclaimCursorPath(stateDir, spoolPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ReclaimUserSpoolSegment 由 per-user helper 调用：在写者锁内确认 .1 段仍是
// 游标绑定的文件、且游标已覆盖完整文件后删除它。活动段（无 .1 后缀）永不由
// 此函数截断，避免与并发追加产生「截断后新数据被旧偏移跳过」的竞争。
func ReclaimUserSpoolSegment(stateDir, segment string) (bool, error) {
	if stateDir == "" || !strings.HasSuffix(segment, EventSegmentSuffix) {
		return false, nil
	}
	cur, err := readReclaimCursor(stateDir, segment)
	if err != nil || cur == nil {
		return false, err
	}
	if cur.Offset != cur.Size {
		return false, nil
	}
	base := strings.TrimSuffix(segment, EventSegmentSuffix)
	lock, err := lockEvent(base)
	if err != nil {
		return false, fmt.Errorf("锁定 %s: %w", base, err)
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Lstat(segment)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected, hasExpected := expectedSpoolOwner(segment)
	if err := validateSpoolInfo(info, expected, hasExpected); err != nil {
		return false, err
	}
	if info.Size() != cur.Size {
		return false, nil
	}
	if cur.HasIdentity {
		dev, ino, ok := spoolFileIdentity(info)
		if !ok || dev != cur.Dev || ino != cur.Ino {
			return false, nil
		}
	} else if info.ModTime().UnixNano() != cur.ModTimeUnixNano {
		// Windows 的 Stat_t 不暴露 Dev/Ino；用不可变 .1 段的大小 + 修改时间
		// 防止把轮转后同尺寸的新段按旧游标删除。
		return false, nil
	}
	if err := os.Remove(segment); err != nil {
		return false, err
	}
	return true, nil
}

// spoolFileIdentity 通过反射读取 Stat_t 的 Dev/Ino，避免为 Windows 引入
// 不存在的字段。Windows 返回 ok=false，调用方退化为路径/大小校验。
func spoolFileIdentity(info os.FileInfo) (uint64, uint64, bool) {
	if info == nil {
		return 0, 0, false
	}
	v := reflect.ValueOf(info.Sys())
	for v.IsValid() && v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, 0, false
		}
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return 0, 0, false
	}
	dev, okDev := uintField(v, "Dev")
	ino, okIno := uintField(v, "Ino")
	if !okDev || !okIno {
		return 0, 0, false
	}
	return dev, ino, true
}

func uintField(v reflect.Value, name string) (uint64, bool) {
	field := v.FieldByName(name)
	if !field.IsValid() {
		return 0, false
	}
	switch field.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return field.Uint(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Int() < 0 {
			return 0, false
		}
		return uint64(field.Int()), true
	default:
		return 0, false
	}
}
