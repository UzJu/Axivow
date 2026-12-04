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
	"sync"
	"time"
)

// SyncMode 选择活动段的 fsync 策略。
type SyncMode int

const (
	// SyncBatched 只在周期刷写、滚段、ACK 删除和关闭时 fsync（默认）。
	SyncBatched SyncMode = iota
	// SyncEach 每次 Append 成功都 fsync，牺牲吞吐换取更强持久性。
	SyncEach
)

// SyncModeFromString 把配置字符串映射为 SyncMode；未知值按 batched 处理
// （配置层已做严格校验）。
func SyncModeFromString(mode string) SyncMode {
	if mode == "each" {
		return SyncEach
	}
	return SyncBatched
}

// Options 是 FileSpool 的打开参数。
type Options struct {
	MaxBytes     int64
	SegmentBytes int64
	SyncMode     SyncMode
	SyncInterval time.Duration
	// Context 可选地约束 v1 队列迁移：取消时迁移回滚并返回 ctx 错误。
	// 为空等价于 context.Background()。
	Context context.Context
}

var (
	// ErrAckOutOfRange 表示 ACK 超过 nextSeq-1；游标不推进，仅计数。
	ErrAckOutOfRange = errors.New("spool ACK 超出已分配序号")
	// ErrQueueClosed 表示队列已关闭。
	ErrQueueClosed = errors.New("spool 已关闭")
)

const (
	defaultMaxBytes       = 512 << 20
	defaultSegmentBytes   = 8 << 20
	defaultSyncIntervalMS = 200
	keyFileName           = "queue.key"
)

// FileSpool 是追加式分段、AES-256-GCM 加密的本地事件队列。
type FileSpool struct {
	mu   sync.Mutex
	fs   fileOps
	dir  string
	aead cipher.AEAD

	maxBytes     int64
	segmentBytes int64
	syncMode     SyncMode
	syncInterval time.Duration
	migrateCtx   context.Context

	nextSeq         uint64
	lastAcked       uint64
	capacityDropped uint64
	corruptRetired  uint64
	lostTail        uint64
	writeFailed     uint64
	ackRejected     uint64
	unclean         bool
	migrated        bool
	migratedRecords uint64

	segs       []segment
	active     *segmentWriter // 非空表示最后一个段可追加
	retired    map[uint64]struct{}
	corruptSeq []uint64
	totalBytes int64

	closed    bool
	release   func() error
	closeOnce sync.Once
	stopCh    chan struct{}
	wg        sync.WaitGroup
}

// OpenFileSpool 打开（或创建）dir 下的队列。仅指定容量上限，其余使用默认值。
func OpenFileSpool(dir string, maxBytes int64) (*FileSpool, error) {
	return OpenFileSpoolWithOptions(dir, Options{MaxBytes: maxBytes})
}

// OpenFileSpoolWithOptions 打开（或创建）dir 下的队列。
func OpenFileSpoolWithOptions(dir string, opts Options) (*FileSpool, error) {
	return openFileSpool(realFS(), dir, opts)
}

// openFileSpool 是同包测试入口，允许注入故障文件系统。
func openFileSpool(fs fileOps, dir string, opts Options) (*FileSpool, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	if opts.SegmentBytes <= 0 {
		opts.SegmentBytes = defaultSegmentBytes
		if half := opts.MaxBytes / 2; half > 0 && half < opts.SegmentBytes {
			opts.SegmentBytes = half
		}
	}
	if opts.SegmentBytes > opts.MaxBytes {
		opts.SegmentBytes = opts.MaxBytes
	}
	if opts.SyncInterval <= 0 {
		opts.SyncInterval = defaultSyncIntervalMS * time.Millisecond
	}
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	release, err := lockQueue(fs, dir)
	if err != nil {
		return nil, err
	}
	s := &FileSpool{
		fs:           fs,
		dir:          dir,
		maxBytes:     opts.MaxBytes,
		segmentBytes: opts.SegmentBytes,
		syncMode:     opts.SyncMode,
		syncInterval: opts.SyncInterval,
		migrateCtx:   opts.Context,
		nextSeq:      1,
		retired:      map[uint64]struct{}{},
		stopCh:       make(chan struct{}),
		release:      release,
	}
	if err := s.init(); err != nil {
		if release != nil {
			_ = release()
		}
		return nil, err
	}
	s.wg.Add(1)
	go s.syncLoop()
	return s, nil
}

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

// AppendFunc 在锁内分配序号并调用 build，然后加密追加到活动段。
// 返回 nil error 表示记录已完整写入（write(2) 无短写）；SyncEach 下同时完成
// fsync。任何失败都消耗序号、计入 WriteFailed，且该 seq 不会出现在 Pending。
func (s *FileSpool) AppendFunc(build func(seq uint64) []byte) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Event{}, ErrQueueClosed
	}
	seq := s.nextSeq
	s.nextSeq++
	payload := build(seq)
	if len(payload) > maxAppendPayload {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, ErrPayloadTooLarge
	}
	rec, err := encodeRecord(s.aead, seq, payload)
	if err != nil {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	// 重试此前 unlink 失败的已覆盖段；失败不影响本次 append。
	_ = s.deleteCoveredLocked()
	if err := s.prepareAppendLocked(seq, len(rec)); err != nil {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	offset := s.active.size
	if err := s.active.append(rec); err != nil {
		s.writeFailed++
		if errors.Is(err, ErrSegmentPoisoned) {
			s.poisonActiveLocked()
		} else {
			// 写失败会在当前段留下序号空洞；严格恢复要求段内 seq 连续，
			// 因此关闭当前段，下一条记录从新段开始（跨段空洞允许）。
			s.rollAfterFailedWriteLocked()
		}
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	if s.syncMode == SyncEach {
		if err := s.active.sync(); err != nil {
			// 记录已写入但未持久化：回滚本记录并计为写失败，避免把无法
			// 保证落盘的事件当作已入队（否则崩溃后会静默丢失）。
			s.writeFailed++
			s.rollbackSyncFailureLocked(offset)
			s.persistMetaLocked()
			return Event{Sequence: seq}, err
		}
	}
	seg := &s.segs[len(s.segs)-1]
	if seg.firstSeq == 0 {
		seg.firstSeq = seq
	}
	seg.records = append(seg.records, recordMeta{
		Seq:    seq,
		Offset: offset,
		Length: int32(len(rec) - recordHeaderSize),
	})
	seg.lastSeq = seq
	seg.bytes = s.active.size
	s.totalBytes += int64(len(rec))
	s.enforceLimitLocked()
	return Event{Sequence: seq}, nil
}

// prepareAppendLocked 保证有可写活动段；写满时 fsync、关闭并滚到新段。
func (s *FileSpool) prepareAppendLocked(seq uint64, recLen int) error {
	if s.active != nil {
		seg := &s.segs[len(s.segs)-1]
		if seg.bytes == 0 || seg.bytes+int64(recLen) <= s.segmentBytes {
			return nil
		}
		if err := s.active.sync(); err != nil {
			return err
		}
		if err := s.active.close(); err != nil {
			return err
		}
		s.active = nil
		s.persistMetaLocked()
	}
	return s.newActiveSegmentLocked(seq)
}

func (s *FileSpool) newActiveSegmentLocked(firstSeq uint64) error {
	path := segmentPath(s.dir, firstSeq)
	w, err := newSegmentWriter(s.fs, path)
	if err != nil {
		return err
	}
	s.segs = append(s.segs, segment{firstSeq: firstSeq, path: path, bytes: w.size})
	s.active = w
	return nil
}

// rollAfterFailedWriteLocked 在写失败后关闭当前段（若段内已有记录），让下一条
// 记录从新段开始。段内 seq 保持连续，恢复时可用严格等式校验帧头；跨段空洞
// 由 WriteFailed 计数解释。空段直接删除，避免留下与首条记录序号不一致的段名。
func (s *FileSpool) rollAfterFailedWriteLocked() {
	if s.active == nil || len(s.segs) == 0 {
		return
	}
	seg := s.segs[len(s.segs)-1]
	_ = s.active.close()
	s.active = nil
	if len(seg.records) > 0 || seg.bytes > 0 {
		return // 保留已写入的完整记录，下次 append 会创建新段
	}
	if err := s.fs.Remove(seg.path); err == nil || errors.Is(err, os.ErrNotExist) {
		s.totalBytes -= seg.bytes
		s.segs = s.segs[:len(s.segs)-1]
	}
	// 删除失败时保留空段；恢复时会丢弃空段，不影响严格校验。
}

// poisonActiveLocked 在短写回滚失败时丢弃活动段：其未确认记录计为损坏缺口。
// 损坏序号写入 corruptSeq 并随 meta 持久化；只有文件真正删除后才从索引移除。
func (s *FileSpool) poisonActiveLocked() {
	if s.active == nil || len(s.segs) == 0 {
		return
	}
	seg := s.segs[len(s.segs)-1]
	_ = s.active.close()
	s.active = nil
	for _, rec := range seg.records {
		if rec.Seq <= s.lastAcked {
			continue
		}
		s.retireSeqLocked(rec.Seq)
	}
	if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		// 文件仍在：保留索引但记录已退休，跳过投递；重启后 corruptSeq 仍标记它们。
		return
	}
	s.totalBytes -= seg.bytes
	s.segs = s.segs[:len(s.segs)-1]
}

// Ack 推进持久化游标，并整段删除 lastSeq ≤ through 的旧段。
//   - through > nextSeq-1 越界：不推进、计入 AckRejected 并返回 ErrAckOutOfRange。
//   - through ≤ lastAcked：仍重试此前 unlink 失败的已覆盖段。
//   - 先持久化新 ACK 再删段，避免“段已删但 ACK 未落盘”在恢复时被误报为
//     LostTail；unlink 失败返回 error，游标已推进，下次 ACK/Append 重试。
func (s *FileSpool) Ack(through uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if s.nextSeq == 0 || through > s.nextSeq-1 {
		s.ackRejected++
		s.persistMetaLocked()
		return ErrAckOutOfRange
	}
	if through <= s.lastAcked {
		return s.deleteCoveredLocked()
	}
	s.lastAcked = through
	s.trimRetiredLocked()
	if err := s.saveMetaLocked(false); err != nil {
		return err
	}
	return s.deleteCoveredLocked()
}

// deleteCoveredLocked 删除所有 lastSeq ≤ lastAcked 的段。删段成功后才更新
// totalBytes 与索引；失败保留段位，后续 Ack/Append 重试。不写 meta（ACK 已在
// 推进时持久化）。
func (s *FileSpool) deleteCoveredLocked() error {
	var firstErr error
	for i := 0; i < len(s.segs); {
		seg := s.segs[i]
		if seg.lastSeq == 0 || seg.lastSeq > s.lastAcked {
			i++
			continue
		}
		if s.active != nil && i == len(s.segs)-1 {
			if err := s.active.sync(); err != nil && firstErr == nil {
				firstErr = err
			}
			if err := s.active.close(); err != nil && firstErr == nil {
				firstErr = err
			}
			s.active = nil
		}
		if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
			i++
			continue
		}
		s.totalBytes -= seg.bytes
		s.segs = append(s.segs[:i], s.segs[i+1:]...)
	}
	return firstErr
}

// trimRetiredLocked 裁剪已确认范围内的损坏序号，避免 meta 与内存集合无限增长。
func (s *FileSpool) trimRetiredLocked() {
	kept := s.corruptSeq[:0]
	for _, seq := range s.corruptSeq {
		if seq > s.lastAcked {
			kept = append(kept, seq)
		}
	}
	s.corruptSeq = kept
	for seq := range s.retired {
		if seq <= s.lastAcked {
			delete(s.retired, seq)
		}
	}
}

// Retire 把一条永远无法投递的记录标记为损坏并计数，并立即持久化 meta。
// 幂等；Pending/ReadBatch 不再返回该序号。单条损坏绝不删除整段。
func (s *FileSpool) Retire(seq uint64, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	return s.retireLocked(seq)
}

// retireLocked 只标记单个 seq：内存 retired 集合 + corruptSeq 持久化列表。
// 超过 maxCorruptSeqs 时按环形保留最新序号（内存集合仍完整），不删除任何段。
func (s *FileSpool) retireLocked(seq uint64) error {
	if seq <= s.lastAcked {
		return nil
	}
	if _, ok := s.retired[seq]; ok {
		return nil
	}
	found := false
	for i := range s.segs {
		for _, rec := range s.segs[i].records {
			if rec.Seq == seq {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return nil
	}
	s.retireSeqLocked(seq)
	return s.saveMetaLocked(false)
}

// retireSeqLocked 记录一个损坏序号并计数；调用方负责持久化。
func (s *FileSpool) retireSeqLocked(seq uint64) {
	if _, ok := s.retired[seq]; ok {
		return
	}
	s.retired[seq] = struct{}{}
	s.corruptRetired++
	if len(s.corruptSeq) < maxCorruptSeqs {
		s.corruptSeq = append(s.corruptSeq, seq)
		return
	}
	// 环形保留最新 maxCorruptSeqs 个；不得因超出上限删除整段。
	copy(s.corruptSeq, s.corruptSeq[1:])
	s.corruptSeq[len(s.corruptSeq)-1] = seq
}

// Pending 是 ReadBatch(after, limit, 0) 的薄包装，保留给旧调用方。
func (s *FileSpool) Pending(after uint64, limit int) ([]Event, error) {
	events, _, err := s.ReadBatch(after, limit, 0)
	return events, err
}

// Stats 返回队列快照。
func (s *FileSpool) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	depth, oldest := s.depthAndOldestLocked()
	return Stats{
		Depth:           depth,
		Bytes:           s.totalBytes,
		OldestSequence:  oldest,
		NextSequence:    s.nextSeq,
		LastAcked:       s.lastAcked,
		Dropped:         s.capacityDropped,
		CapacityDropped: s.capacityDropped,
		CorruptRetired:  s.corruptRetired,
		LostTail:        s.lostTail,
		WriteFailed:     s.writeFailed,
		AckRejected:     s.ackRejected,
		Unclean:         s.unclean,
		Migrated:        s.migrated,
		MigratedRecords: s.migratedRecords,
	}
}

// Close 刷写活动段、写 Clean=true 并释放单实例锁。
func (s *FileSpool) Close() error {
	s.closeOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	var firstErr error
	if s.active != nil {
		if err := s.active.sync(); err != nil {
			firstErr = err
		}
		if err := s.active.close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.active = nil
	}
	if err := s.saveMetaLocked(true); err != nil && firstErr == nil {
		firstErr = err
	}
	release := s.release
	s.release = nil
	s.mu.Unlock()
	if release != nil {
		if err := release(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Depth 返回当前待 ACK 的事件数。
func (s *FileSpool) Depth() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	depth, _ := s.depthAndOldestLocked()
	return depth
}

// Dropped 返回因容量满而淘汰的事件数。
func (s *FileSpool) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.capacityDropped > uint64(^uint(0)>>1) {
		return int(^uint(0) >> 1)
	}
	return int(s.capacityDropped)
}

// LastAcked 返回 Backend 已确认的最高序号。
func (s *FileSpool) LastAcked() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAcked
}

// NextSequence 返回下一个将分配的序号。
func (s *FileSpool) NextSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextSeq
}

func (s *FileSpool) depthAndOldestLocked() (int, uint64) {
	depth := 0
	var oldest uint64
	for _, seg := range s.segs {
		for _, rec := range seg.records {
			if rec.Seq <= s.lastAcked {
				continue
			}
			if _, ok := s.retired[rec.Seq]; ok {
				continue
			}
			depth++
			if oldest == 0 || rec.Seq < oldest {
				oldest = rec.Seq
			}
		}
	}
	return depth, oldest
}

// enforceLimitLocked 在超过容量时删除最旧的非活动段，未确认 seq 计入
// CapacityDropped。绝不改写 lastAcked（淘汰不是送达）。
func (s *FileSpool) enforceLimitLocked() {
	if s.maxBytes <= 0 || s.totalBytes <= s.maxBytes {
		return
	}
	for s.totalBytes > s.maxBytes && len(s.segs) > 1 {
		seg := s.segs[0]
		dropped := uint64(0)
		for _, rec := range seg.records {
			if rec.Seq <= s.lastAcked {
				continue
			}
			if _, ok := s.retired[rec.Seq]; ok {
				continue
			}
			dropped++
		}
		if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return
		}
		s.capacityDropped += dropped
		s.totalBytes -= seg.bytes
		s.segs = s.segs[1:]
	}
}

func (s *FileSpool) saveMetaLocked(clean bool) error {
	m := metaV2{
		Version:         2,
		NextSequence:    s.nextSeq,
		AckThrough:      s.lastAcked,
		CapacityDropped: s.capacityDropped,
		CorruptRetired:  s.corruptRetired,
		LostTail:        s.lostTail,
		WriteFailed:     s.writeFailed,
		AckRejected:     s.ackRejected,
		CorruptSeqs:     append([]uint64(nil), s.corruptSeq...),
		Clean:           clean,
	}
	return saveMetaAtomic(s.fs, s.dir, m)
}

// persistMetaLocked 是热路径的 best-effort 元数据刷写；失败不阻断 append。
func (s *FileSpool) persistMetaLocked() {
	_ = s.saveMetaLocked(false)
}

// syncLoop 按 sync_interval 周期 fsync 活动段并顺带刷 meta。
func (s *FileSpool) syncLoop() {
	defer s.wg.Done()
	for {
		s.mu.Lock()
		interval := s.syncInterval
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		wait := interval
		if wait <= 0 {
			wait = time.Second // 配置为 0 时只轮询是否关闭
		}
		select {
		case <-s.stopCh:
			return
		case <-time.After(wait):
		}
		s.mu.Lock()
		if !s.closed && s.syncInterval > 0 {
			if s.active != nil {
				_ = s.active.sync()
			}
			s.persistMetaLocked()
		}
		s.mu.Unlock()
	}
}
