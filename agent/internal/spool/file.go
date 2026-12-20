package spool

import (
	"context"
	"crypto/cipher"
	"errors"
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

	// segmentDirty 表示活动段存在尚未 fsync 的写入；metaDirty 表示内存中的
	// 持久化字段（序号游标、计数等）尚未落盘。周期同步只在对应标记为真时
	// 执行，成功后才清除；失败保留标记以便下个周期重试。
	segmentDirty bool
	metaDirty    bool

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
