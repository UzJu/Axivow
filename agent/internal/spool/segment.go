package spool

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// recordHeaderSize 是记录帧头：seq uint64 + bodyLen uint32。
	recordHeaderSize = 12
	// maxRecordBody 是读取兼容上限（沿用 v1 的 16 MiB 帧上限）。
	maxRecordBody = 16 << 20
	// maxAppendPayload 是新事件写入上限：与 transport 的 8 MiB 发送上限对齐，
	// 并留出 proto 封装余量。超过上限的事件会让 flush 永久重试并引发重连风暴，
	// 因此在 spool 入口直接拒绝并计为写失败/覆盖缺口。
	maxAppendPayload = 7 << 20
	// minRecordBody 是 nonce(12) + GCM tag(16)。
	minRecordBody = 12 + 16

	segmentPrefix = "seg-"
	segmentSuffix = ".log"
)

var (
	// ErrRecordTooLarge 表示单条记录超过 maxRecordBody。
	ErrRecordTooLarge = errors.New("spool 记录超过上限")
	// ErrRecordCorrupt 表示记录帧损坏或 AEAD 校验失败。
	ErrRecordCorrupt = errors.New("spool 记录损坏")
	// ErrRecordEmpty 表示 build 返回 nil，记录无法写入。
	ErrRecordEmpty = errors.New("spool 记录内容为空")
	// ErrPayloadTooLarge 表示单条事件超过发送上限，必须由调用方记缺口。
	ErrPayloadTooLarge = errors.New("spool 单条事件超过发送上限")
	// ErrSegmentPoisoned 表示活动段短写回滚失败，必须切换新段。
	ErrSegmentPoisoned = errors.New("spool 活动段已损坏，已切换新段")
)

// recordMeta 描述段内一条记录的位置。
type recordMeta struct {
	Seq    uint64
	Offset int64
	Length int32
}

// segment 是一个分段日志文件及其已扫描索引。lastSeq 为 0 表示空段。
type segment struct {
	firstSeq uint64
	lastSeq  uint64
	path     string
	bytes    int64
	records  []recordMeta
}

// encodeRecord 生成一条完整记录。payload 为 nil 或超限时返回 error。
// 记录帧：seq(8) | bodyLen(4) | nonce(12) | ciphertext+tag。
// 新记录的 AAD 为 12 字节帧头，用于校验 seq 与长度未被篡改。
func encodeRecord(aead cipher.AEAD, seq uint64, payload []byte) ([]byte, error) {
	if payload == nil {
		return nil, ErrRecordEmpty
	}
	bodyLen := aead.NonceSize() + len(payload) + aead.Overhead()
	if bodyLen > maxRecordBody {
		return nil, ErrRecordTooLarge
	}
	header := make([]byte, recordHeaderSize)
	binary.BigEndian.PutUint64(header[0:8], seq)
	binary.BigEndian.PutUint32(header[8:12], uint32(bodyLen))

	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("spool 生成 nonce: %w", err)
	}
	rec := make([]byte, 0, recordHeaderSize+bodyLen)
	rec = append(rec, header...)
	rec = append(rec, nonce...)
	rec = aead.Seal(rec, nonce, payload, header)
	return rec, nil
}

// decodeRecord 校验长度/序号并用 AAD=帧头 原地解封。
// v1 记录在迁移时已重新加密为带 AAD 的 v2 帧，因此普通恢复路径不再接受
// AAD=nil 的旧帧：未经认证的帧头 seq 不能被信任。任何长度异常都在切片前
// 返回 ErrRecordCorrupt，绝不 panic。
func decodeRecord(aead cipher.AEAD, header []byte, body []byte) ([]byte, error) {
	if len(header) != recordHeaderSize {
		return nil, ErrRecordCorrupt
	}
	bodyLen := binary.BigEndian.Uint32(header[8:12])
	if bodyLen < minRecordBody || bodyLen > maxRecordBody || int(bodyLen) != len(body) {
		return nil, ErrRecordCorrupt
	}
	nonceSize := aead.NonceSize()
	if len(body) < nonceSize {
		return nil, ErrRecordCorrupt
	}
	nonce := body[:nonceSize]
	ciphertext := body[nonceSize:]
	plain, err := aead.Open(ciphertext[:0], nonce, ciphertext, header)
	if err != nil {
		return nil, ErrRecordCorrupt
	}
	return plain, nil
}

// segmentPath 返回段文件路径 seg-%020d.log。
func segmentPath(dir string, firstSeq uint64) string {
	return filepath.Join(dir, fmt.Sprintf("%s%020d%s", segmentPrefix, firstSeq, segmentSuffix))
}

// parseSegmentName 解析段文件名中的 firstSeq。
func parseSegmentName(name string) (uint64, bool) {
	if !strings.HasPrefix(name, segmentPrefix) || !strings.HasSuffix(name, segmentSuffix) {
		return 0, false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(name, segmentPrefix), segmentSuffix)
	if len(digits) != 20 {
		return 0, false
	}
	seq, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	return seq, true
}

// segmentWriter 只向活动段追加；短写时回滚到写前长度。
type segmentWriter struct {
	fs   fileOps
	path string
	f    appendFile
	size int64
}

// newSegmentWriter 打开（或创建）一个段用于追加。
func newSegmentWriter(fs fileOps, path string) (*segmentWriter, error) {
	f, err := fs.OpenAppend(path)
	if err != nil {
		return nil, err
	}
	size, _, err := fs.Stat(path)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &segmentWriter{fs: fs, path: path, f: f, size: size}, nil
}

// append 完整写入一条记录。短写或写错误时回滚到写前长度；回滚失败返回
// ErrSegmentPoisoned，调用方必须丢弃该段。
func (w *segmentWriter) append(rec []byte) error {
	before := w.size
	n, err := w.f.Write(rec)
	w.size += int64(n)
	if err != nil || n != len(rec) {
		if terr := w.f.Truncate(before); terr != nil {
			return fmt.Errorf("%w: 回滚短写失败: %v", ErrSegmentPoisoned, terr)
		}
		w.size = before
		if err == nil {
			err = io.ErrShortWrite
		}
		return err
	}
	return nil
}

func (w *segmentWriter) sync() error { return w.f.Sync() }

// truncate 回退活动段到指定长度（抵消一条未持久化的追加）。
func (w *segmentWriter) truncate(size int64) error {
	if err := w.f.Truncate(size); err != nil {
		return err
	}
	w.size = size
	return nil
}

func (w *segmentWriter) close() error { return w.f.Close() }

// dropCache 在段数据 fsync 后释放其页缓存（best-effort）。
func (w *segmentWriter) dropCache() error { return dropAppendCache(w.f) }

// scanSegment 顺序扫描一个段文件，构建记录索引。
// expected 是该段首条记录必须严格相等的序号（来自文件名）。段内写失败会
// 触发滚段，因此段内序号必须连续；任何前跳或回退都视为损坏并停止扫描，
// 绝不信任未认证帧头里的 seq。repairTail 为 true 时（活动段）会在正常到达
// 文件尾的残尾处截断；真实 I/O 错误立即返回错误且不截断文件。只有完整扫描
// 成功且非活动段（repairTail=false）才释放页缓存；取消、读取出错或活动段保留
// 缓存。返回的 int64 是最后一个完整记录的结束偏移，用于非活动段的损坏截断。
func scanSegment(fs fileOps, path string, expected uint64, repairTail bool) (segment, int64, error) {
	return scanSegmentFrames(context.Background(), fs, path, expected, false, repairTail, 0)
}

// scanLegacySegment 解析 v1 帧（无 AAD），仅用于迁移输入。旧版写失败会在
// 单文件里留下序号空洞，因此允许前跳但不允许回退；这不是普通恢复路径。
func scanLegacySegment(fs fileOps, path string) (segment, int64, error) {
	return scanSegmentFrames(context.Background(), fs, path, 0, true, false, 0)
}

// scanLegacySegmentCtx 是可取消、可跳过已 ACK 前缀的 v1 扫描：seq ≤
// skipThrough 的记录只校验帧头并跳过记录体，不再解密重加密，避免大文件
// 迁移把已确认记录全部重写。
func scanLegacySegmentCtx(ctx context.Context, fs fileOps, path string, skipThrough uint64) (segment, int64, error) {
	return scanSegmentFrames(ctx, fs, path, 0, true, false, skipThrough)
}

func scanSegmentFrames(ctx context.Context, fs fileOps, path string, expected uint64, allowHoles, repairTail bool, skipThrough uint64) (segment, int64, error) {
	seg := segment{firstSeq: expected, path: path}
	size, exists, err := fs.Stat(path)
	if err != nil {
		return seg, 0, err
	}
	if !exists {
		return seg, 0, nil
	}
	seg.bytes = size
	f, err := fs.OpenRead(path)
	if err != nil {
		return seg, 0, err
	}
	scanOK := true
	defer func() {
		if scanOK && !repairTail {
			_ = closeReadDroppingCache(f)
			return
		}
		_ = f.Close()
	}()

	// 大文件（v1 队列可达数 GB）逐条 ReadAt 会产生千万级系统调用；用窗口
	// 缓冲顺序读取，只对超过窗口的记录体直接读。
	rd := newScanReader(f, 1<<20)
	header := make([]byte, recordHeaderSize)

	var off int64
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				scanOK = false
				return seg, off, err
			}
		}
		if off+recordHeaderSize > size {
			break
		}
		n, rerr := rd.readAt(header, off)
		if n < recordHeaderSize {
			if isScanReadError(rerr) {
				scanOK = false
				return seg, off, fmt.Errorf("扫描段 %s 偏移 %d 读取记录头失败: %w", path, off, rerr)
			}
			break // 残尾：不足一个帧头
		}
		bodyLen := int64(binary.BigEndian.Uint32(header[8:12]))
		if bodyLen < minRecordBody || bodyLen > maxRecordBody ||
			off+int64(recordHeaderSize)+bodyLen > size {
			break // 非法长度或残尾
		}
		seq := binary.BigEndian.Uint64(header[0:8])
		if allowHoles {
			if seq < expected {
				break // 回退视为损坏
			}
		} else if seq != expected {
			break // 前跳或回退都不可信
		}
		if skipThrough > 0 && seq <= skipThrough {
			// 已 ACK：只需帧头推进偏移，不读记录体。
			expected = seq + 1
			off += recordHeaderSize + bodyLen
			continue
		}
		body := make([]byte, bodyLen)
		bn, berr := rd.readAt(body, off+recordHeaderSize)
		if int64(bn) < bodyLen {
			if isScanReadError(berr) {
				scanOK = false
				return seg, off, fmt.Errorf("扫描段 %s 偏移 %d 读取记录体失败: %w", path, off+recordHeaderSize, berr)
			}
			break
		}
		seg.records = append(seg.records, recordMeta{Seq: seq, Offset: off, Length: int32(bodyLen)})
		seg.lastSeq = seq
		expected = seq + 1
		off += recordHeaderSize + bodyLen
	}
	if len(seg.records) > 0 {
		seg.firstSeq = seg.records[0].Seq
	}
	lastGood := off
	if repairTail && lastGood < size {
		w, err := fs.OpenAppend(path)
		if err != nil {
			scanOK = false
			return seg, lastGood, err
		}
		if err := w.Truncate(lastGood); err != nil {
			_ = w.Close()
			scanOK = false
			return seg, lastGood, err
		}
		if err := w.Sync(); err != nil {
			_ = w.Close()
			scanOK = false
			return seg, lastGood, err
		}
		_ = w.Close()
		seg.bytes = lastGood
	}
	return seg, lastGood, nil
}

// isScanReadError 判断扫描短读是否由真实 I/O 错误引起，而不是正常的文件尾。
func isScanReadError(err error) bool {
	return err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)
}

// scanReader 是扫描用的小窗缓冲读取器：顺序访问命中窗口时不再发起系统调用，
// 记录体大于窗口时回退到直接 ReadAt。
type scanReader struct {
	f    readFile
	buf  []byte
	base int64
	n    int
}

func newScanReader(f readFile, window int) *scanReader {
	if window <= 0 {
		window = 1 << 20
	}
	return &scanReader{f: f, buf: make([]byte, window)}
}

func (r *scanReader) readAt(p []byte, off int64) (int, error) {
	if len(p) > len(r.buf) {
		return r.f.ReadAt(p, off)
	}
	if r.n == 0 || off < r.base || off+int64(len(p)) > r.base+int64(r.n) {
		n, err := r.f.ReadAt(r.buf, off)
		r.base, r.n = off, n
		if n < len(p) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		// ReadAt 可能同时返回 io.EOF 与足够数据；已满足请求时忽略它。
	}
	copy(p, r.buf[off-r.base:off-r.base+int64(len(p))])
	return len(p), nil
}

// readRecordAt 读取并解密一条已索引记录，校验帧头序号与索引一致。
// 记录在缓冲区中原地解密，避免批量读为每条记录额外分配明文。
func readRecordAt(aead cipher.AEAD, f readFile, rec recordMeta) ([]byte, error) {
	buf := make([]byte, recordHeaderSize+int(rec.Length))
	n, err := f.ReadAt(buf, rec.Offset)
	if n < len(buf) {
		if err == nil || errors.Is(err, io.EOF) {
			return nil, ErrRecordCorrupt
		}
		return nil, err
	}
	if binary.BigEndian.Uint64(buf[0:8]) != rec.Seq {
		return nil, ErrRecordCorrupt
	}
	return decodeRecord(aead, buf[:recordHeaderSize], buf[recordHeaderSize:])
}
