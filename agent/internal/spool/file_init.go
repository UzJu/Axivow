package spool

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// init 完成密钥加载、元数据读取、v1 迁移、段恢复和活动段准备。
func (s *FileSpool) init() error {
	if err := s.loadKey(); err != nil {
		return err
	}
	m, ok, err := loadMeta(s.fs, s.dir)
	if err != nil {
		return err
	}
	if !ok {
		// 缺失视为全新队列；损坏时 loadMeta 返回 Clean=false，标志非正常关闭。
		if m.Clean {
			m = metaV2{Version: 2, Clean: true}
		}
	}
	migrateCtx := s.migrateCtx
	if migrateCtx == nil {
		migrateCtx = context.Background()
	}
	migrated, migratedRecords, err := migrateLegacy(migrateCtx, s.fs, s.dir, s.segmentBytes, s.aead)
	if err != nil {
		return err
	}
	if migrated {
		s.migrated = true
		s.migratedRecords = uint64(migratedRecords)
		if reloaded, ok, err := loadMeta(s.fs, s.dir); err != nil {
			return err
		} else if ok {
			m = reloaded
		}
	}

	s.unclean = !m.Clean
	s.lastAcked = m.AckThrough
	s.capacityDropped = m.CapacityDropped
	s.corruptRetired = m.CorruptRetired
	s.lostTail = m.LostTail
	s.writeFailed = m.WriteFailed
	s.ackRejected = m.AckRejected
	s.corruptSeq = append(s.corruptSeq[:0], m.CorruptSeqs...)
	for _, seq := range m.CorruptSeqs {
		s.retired[seq] = struct{}{}
	}

	segs, _, err := recoverSegments(s.fs, s.dir, &m)
	if err != nil {
		return err
	}
	s.segs = segs
	s.nextSeq = m.NextSequence
	if s.nextSeq == 0 {
		s.nextSeq = 1
	}
	s.lastAcked = m.AckThrough
	s.corruptRetired = m.CorruptRetired
	s.lostTail = m.LostTail
	s.trimRetiredLocked()
	s.totalBytes = 0
	for _, seg := range s.segs {
		s.totalBytes += seg.bytes
	}

	if len(s.segs) > 0 {
		last := &s.segs[len(s.segs)-1]
		if last.bytes < s.segmentBytes {
			w, err := newSegmentWriter(s.fs, last.path)
			if err != nil {
				return err
			}
			s.active = w
		}
	}
	if s.active == nil {
		if err := s.newActiveSegmentLocked(s.nextSeq); err != nil {
			return err
		}
	}
	// 标记本轮运行未正常关闭；Close 会改写为 Clean=true。
	return s.saveMetaLocked(false)
}

// loadKey 读取或创建目录内 0600 的 32 字节随机密钥。
func (s *FileSpool) loadKey() error {
	path := filepath.Join(s.dir, keyFileName)
	raw, err := readAllFile(s.fs, path)
	if err == nil {
		if len(raw) != 32 {
			return errors.New("队列密钥长度无效")
		}
		return s.initAEAD(raw)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	tmp, err := s.fs.CreateTemp(s.dir, ".key-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = s.fs.Remove(name)
		return err
	}
	n, err := tmp.Write(key)
	if err != nil {
		return fail(err)
	}
	if n != len(key) {
		return fail(fmt.Errorf("写队列密钥短写: %d/%d", n, len(key)))
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = s.fs.Remove(name)
		return err
	}
	if err := s.fs.Rename(name, path); err != nil {
		_ = s.fs.Remove(name)
		return err
	}
	syncDir(s.fs, s.dir)
	return s.initAEAD(key)
}

func (s *FileSpool) initAEAD(key []byte) error {
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	s.aead = aead
	return nil
}
