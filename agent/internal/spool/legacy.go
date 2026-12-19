package spool

import (
	"context"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// legacyQueueLog 是 v1 的单文件队列；迁移后备份为 queue.log.v1。
const legacyQueueLog = "queue.log"

// legacyBackupSuffix 是迁移备份后缀，用于人工回滚。
const legacyBackupSuffix = ".v1"

// ErrLegacyResidue 表示检测到 v1 queue.log 与新格式分段并存，无法安全自动
// 迁移或继续启动。
var ErrLegacyResidue = errors.New("检测到 v1 queue.log 与残留 seg-*.log，请人工确认后删除残留分段再启动")

// legacyMeta 是 v1 queue.meta 的格式（无 CRC）。
type legacyMeta struct {
	LastAcked uint64 `json:"last_acked"`
	Dropped   uint64 `json:"dropped"`
	NextSeq   uint64 `json:"next_seq"`
}

// migrateLegacy 把 v1 queue.log 迁移为分段日志。
//
// 只有「存在 queue.log」时才执行；若同时存在 seg-*.log 则返回 ErrLegacyResidue，
// 绝不静默跳过或覆盖。每个 v1 记录用旧格式（AAD=nil）解密后重新以 v2 格式
// （AAD=帧头）加密写入新段，因此恢复路径不再需要信任未认证的帧头 seq。
// 新段严格连续；旧文件里的序号空洞或无法解密的记录会让迁移明确失败并保留
// 原文件，便于人工处理。原文件重命名为 *.v1 保留用于回滚。
func migrateLegacy(ctx context.Context, fs fileOps, dir string, segmentBytes int64, aead cipher.AEAD) (bool, int, error) {
	logPath := filepath.Join(dir, legacyQueueLog)
	_, exists, err := fs.Stat(logPath)
	if err != nil {
		return false, 0, err
	}
	if !exists {
		return false, 0, nil
	}
	names, err := fs.ReadDir(dir)
	if err != nil {
		return false, 0, err
	}
	for _, name := range names {
		if _, ok := parseSegmentName(name); ok {
			return false, 0, ErrLegacyResidue
		}
	}
	if segmentBytes <= 0 {
		segmentBytes = 8 << 20
	}

	// 先读 v1 游标：seq ≤ last_acked 的记录不再迁移（旧版已确认），避免把
	// 巨型已确认日志整体解密重写。
	var vm legacyMeta
	if raw, err := readAllFile(fs, metaPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &vm)
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, 0, err
	}

	scanned, lastGood, err := scanLegacySegmentCtx(ctx, fs, logPath, vm.LastAcked)
	if err != nil {
		return false, 0, err
	}
	if lastGood < scanned.bytes {
		// 截断残尾；完整记录不受影响。
		w, err := fs.OpenAppend(logPath)
		if err != nil {
			return false, 0, err
		}
		if err := w.Truncate(lastGood); err != nil {
			_ = w.Close()
			return false, 0, err
		}
		if err := w.Sync(); err != nil {
			_ = w.Close()
			return false, 0, err
		}
		_ = w.Close()
	}

	src, err := fs.OpenRead(logPath)
	if err != nil {
		return false, 0, err
	}
	srcClosed := false
	defer func() {
		if !srcClosed {
			_ = src.Close()
		}
	}()

	var (
		created     []string
		cur         *segmentWriter
		curLen      int64
		curLastSeq  uint64
		records     int
		maxSeq      uint64
		logBackup   = logPath + legacyBackupSuffix
		metaBackup  = metaPath(dir) + legacyBackupSuffix
		logRenamed  bool
		metaRenamed bool
	)
	cleanup := func() {
		if cur != nil {
			_ = cur.close()
			cur = nil
		}
		for _, p := range created {
			_ = fs.Remove(p)
		}
		// 迁移中途失败：恢复原文件，保证旧数据可重试。
		if metaRenamed {
			_ = fs.Rename(metaBackup, metaPath(dir))
		}
		if logRenamed {
			_ = fs.Rename(logBackup, logPath)
		}
	}
	fail := func(err error) (bool, int, error) {
		cleanup()
		return false, 0, err
	}

	for _, rec := range scanned.records {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		raw := make([]byte, recordHeaderSize+int(rec.Length))
		n, rerr := src.ReadAt(raw, rec.Offset)
		if n < len(raw) {
			if rerr == nil {
				rerr = ErrRecordCorrupt
			}
			return fail(rerr)
		}
		nonceSize := aead.NonceSize()
		nonce := raw[recordHeaderSize : recordHeaderSize+nonceSize]
		ciphertext := raw[recordHeaderSize+nonceSize:]
		plain, derr := aead.Open(nil, nonce, ciphertext, nil)
		if derr != nil {
			return fail(fmt.Errorf("v1 记录 seq=%d 无法解密: %w", rec.Seq, ErrRecordCorrupt))
		}
		v2, eerr := encodeRecord(aead, rec.Seq, plain)
		if eerr != nil {
			return fail(fmt.Errorf("重新加密 v1 记录 seq=%d: %w", rec.Seq, eerr))
		}
		// 新段必须严格连续；空洞或损坏点强制切段（跨段缺口由恢复计数）。
		if cur == nil || (curLen > 0 && (curLen+int64(len(v2)) > segmentBytes || rec.Seq != curLastSeq+1)) {
			if cur != nil {
				if err := cur.sync(); err != nil {
					return fail(err)
				}
				_ = cur.dropCache()
				if err := cur.close(); err != nil {
					return fail(err)
				}
				cur = nil
			}
			p := segmentPath(dir, rec.Seq)
			w, werr := newSegmentWriter(fs, p)
			if werr != nil {
				return fail(werr)
			}
			cur = w
			curLen = 0
			created = append(created, p)
		}
		if err := cur.append(v2); err != nil {
			return fail(err)
		}
		curLen += int64(len(v2))
		curLastSeq = rec.Seq
		records++
		if rec.Seq > maxSeq {
			maxSeq = rec.Seq
		}
	}
	if cur != nil {
		if err := cur.sync(); err != nil {
			return fail(err)
		}
		_ = cur.dropCache()
		if err := cur.close(); err != nil {
			return fail(err)
		}
		cur = nil
	}
	// Windows 不允许重命名仍被打开的文件：必须先关闭源文件再备份原名。
	if err := closeReadDroppingCache(src); err != nil {
		return fail(err)
	}
	srcClosed = true
	// 段内容落盘后再改原文件名，保证崩溃后要么完整迁移、要么保留旧文件。
	syncDir(fs, dir)

	// 备份原文件；目标已存在时先移除（回滚流程不会留下同名备份）。
	_ = fs.Remove(logBackup)
	if err := fs.Rename(logPath, logBackup); err != nil {
		return fail(err)
	}
	logRenamed = true
	if _, ok, err := fs.Stat(metaBackup); err == nil && ok {
		_ = fs.Remove(metaBackup)
	}
	if _, ok, err := fs.Stat(metaPath(dir)); err == nil && ok {
		if err := fs.Rename(metaPath(dir), metaBackup); err != nil {
			return fail(err)
		}
		metaRenamed = true
	}
	syncDir(fs, dir)

	next := vm.NextSeq
	if maxSeq+1 > next {
		next = maxSeq + 1
	}
	if vm.LastAcked+1 > next {
		next = vm.LastAcked + 1
	}
	if next == 0 {
		next = 1
	}
	// v1 的 last_acked 可能包含旧版淘汰造成的虚报 ACK；迁移后直接视为已确认，
	// 不重复计为容量缺口。
	m := metaV2{
		Version:      2,
		NextSequence: next,
		AckThrough:   vm.LastAcked,
		Clean:        true,
	}
	if err := saveMetaAtomic(fs, dir, m); err != nil {
		return fail(err)
	}
	syncDir(fs, dir)
	return true, records, nil
}
