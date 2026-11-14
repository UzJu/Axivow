package spool

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
)

// metaFileName 是队列元数据文件名。v1 迁移会把它备份为 queue.meta.v1。
const metaFileName = "queue.meta"

// maxCorruptSeqs 是 meta 中持久化的损坏序号上限；超过后整段退休。
const maxCorruptSeqs = 256

// metaV2 是队列头指针。写入采用 CRC32 前缀 + JSON，避免半写 JSON 被误解析。
type metaV2 struct {
	Version         int      `json:"version"` // 固定 2
	NextSequence    uint64   `json:"next_sequence"`
	AckThrough      uint64   `json:"ack_through"`
	CapacityDropped uint64   `json:"capacity_dropped"`
	CorruptRetired  uint64   `json:"corrupt_retired"`
	LostTail        uint64   `json:"lost_tail"`
	WriteFailed     uint64   `json:"write_failed"`
	AckRejected     uint64   `json:"ack_rejected"`
	CorruptSeqs     []uint64 `json:"corrupt_seqs,omitempty"`
	Clean           bool     `json:"clean"`
}

func metaPath(dir string) string { return filepath.Join(dir, metaFileName) }

// loadMeta 读取并校验 meta v2。
//   - 文件不存在：返回 (Clean=true, ok=false)，视为全新队列。
//   - 文件损坏 / CRC 不符 / 字段越界：返回 (Clean=false, ok=false, nil) 并计数，
//     由调用方按段重建，绝不阻止启动。
func loadMeta(fs fileOps, dir string) (metaV2, bool, error) {
	raw, err := readAllFile(fs, metaPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return metaV2{Version: 2, Clean: true}, false, nil
	}
	if err != nil {
		return metaV2{Version: 2}, false, err
	}
	bad := metaV2{Version: 2, Clean: false}
	if len(raw) < 4 {
		return bad, false, nil
	}
	sum := binary.BigEndian.Uint32(raw[:4])
	payload := raw[4:]
	if crc32.ChecksumIEEE(payload) != sum {
		return bad, false, nil
	}
	var m metaV2
	if err := json.Unmarshal(payload, &m); err != nil {
		return bad, false, nil
	}
	if m.Version != 2 {
		return bad, false, nil
	}
	return m, true, nil
}

// saveMetaAtomic 原子写 meta：CreateTemp → Write → Sync → Close → Rename → SyncDir。
func saveMetaAtomic(fs fileOps, dir string, m metaV2) error {
	if m.Version == 0 {
		m.Version = 2
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	raw := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(raw[:4], crc32.ChecksumIEEE(payload))
	copy(raw[4:], payload)

	tmp, err := fs.CreateTemp(dir, ".meta-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = fs.Remove(name)
		return err
	}
	n, err := tmp.Write(raw)
	if err != nil {
		return fail(err)
	}
	if n != len(raw) {
		return fail(fmt.Errorf("写 meta 短写: %d/%d", n, len(raw)))
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = fs.Remove(name)
		return err
	}
	if err := fs.Rename(name, metaPath(dir)); err != nil {
		_ = fs.Remove(name)
		return err
	}
	syncDir(fs, dir)
	return nil
}
