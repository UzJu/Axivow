package spool

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// FileSpool is a bounded, encrypted, file-backed event queue. Records survive
// daemon restarts, are removed only after the backend ACKs them, and the
// oldest unacked records are evicted (counted as dropped) when the size limit
// is exceeded. Payloads are encrypted with an AES-256-GCM key stored beside the
// queue with 0600 permissions.
type FileSpool struct {
	mu        sync.Mutex
	dir       string
	logPath   string
	metaPath  string
	maxBytes  int64
	aead      cipher.AEAD
	nextSeq   uint64
	lastAcked uint64
	dropped   uint64
	index     []recordMeta
}

type recordMeta struct {
	Seq    uint64
	Offset int64
	Length int32
}

type meta struct {
	LastAcked uint64 `json:"last_acked"`
	Dropped   uint64 `json:"dropped"`
	NextSeq   uint64 `json:"next_seq"`
}

const recordHeader = 8 + 4 // seq + ciphertext length

// OpenFileSpool opens (or creates) the queue in dir.
func OpenFileSpool(dir string, maxBytes int64) (*FileSpool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateKey(filepath.Join(dir, "queue.key"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &FileSpool{
		dir:      dir,
		logPath:  filepath.Join(dir, "queue.log"),
		metaPath: filepath.Join(dir, "queue.meta"),
		maxBytes: maxBytes,
		aead:     aead,
		nextSeq:  1,
	}
	if err := s.loadMeta(); err != nil {
		return nil, err
	}
	if err := s.rebuildIndex(); err != nil {
		return nil, err
	}
	return s, nil
}

func loadOrCreateKey(path string) ([]byte, error) {
	if data, err := os.ReadFile(path); err == nil {
		if len(data) != 32 {
			return nil, errors.New("队列密钥长度无效")
		}
		return data, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *FileSpool) loadMeta() error {
	data, err := os.ReadFile(s.metaPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var m meta
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	s.lastAcked = m.LastAcked
	s.dropped = m.Dropped
	if m.NextSeq > 1 {
		s.nextSeq = m.NextSeq
	}
	return nil
}

func (s *FileSpool) saveMeta() error {
	m := meta{LastAcked: s.lastAcked, Dropped: s.dropped, NextSeq: s.nextSeq}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := s.metaPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.metaPath)
}

// rebuildIndex scans the log to recover record offsets and the next sequence.
func (s *FileSpool) rebuildIndex() error {
	s.index = nil
	f, err := os.Open(s.logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var offset int64
	for {
		var seq uint64
		var length int32
		if err := binary.Read(f, binary.BigEndian, &seq); err != nil {
			break
		}
		if err := binary.Read(f, binary.BigEndian, &length); err != nil {
			break
		}
		if length <= 0 || length > 16<<20 {
			break
		}
		s.index = append(s.index, recordMeta{Seq: seq, Offset: offset, Length: length})
		if seq >= s.nextSeq {
			s.nextSeq = seq + 1
		}
		offset += int64(recordHeader) + int64(length)
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			break
		}
	}
	return s.saveMeta()
}

// AppendFunc encrypts and appends one record, returning its sequence.
func (s *FileSpool) AppendFunc(build func(seq uint64) []byte) Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := s.nextSeq
	payload := build(seq)
	s.nextSeq++

	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Event{Sequence: seq}
	}
	ciphertext := s.aead.Seal(nil, nonce, payload, nil)
	// wire record: seq | length(nonce+ct) | nonce | ct
	record := make([]byte, 0, recordHeader+len(nonce)+len(ciphertext))
	record = binary.BigEndian.AppendUint64(record, seq)
	record = binary.BigEndian.AppendUint32(record, uint32(len(nonce)+len(ciphertext)))
	record = append(record, nonce...)
	record = append(record, ciphertext...)

	offset := int64(0)
	if len(s.index) > 0 {
		last := s.index[len(s.index)-1]
		offset = last.Offset + int64(recordHeader) + int64(last.Length)
	}
	f, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Event{Sequence: seq}
	}
	if _, err := f.Write(record); err == nil {
		s.index = append(s.index, recordMeta{Seq: seq, Offset: offset, Length: int32(len(record) - recordHeader)})
	}
	_ = f.Close()

	s.enforceLimitLocked()
	_ = s.saveMeta()
	return Event{Sequence: seq}
}

// Pending decrypts records with seq > after, up to limit.
func (s *FileSpool) Pending(after uint64, limit int) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Event
	for _, m := range s.index {
		if m.Seq <= after {
			continue
		}
		payload, err := s.readRecord(m)
		if err != nil {
			continue
		}
		out = append(out, Event{Sequence: m.Seq, Data: payload})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (s *FileSpool) readRecord(m recordMeta) ([]byte, error) {
	f, err := os.Open(s.logPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, recordHeader+int(m.Length))
	if _, err := f.ReadAt(buf, m.Offset); err != nil {
		return nil, err
	}
	body := buf[recordHeader:]
	nonce := body[:s.aead.NonceSize()]
	return s.aead.Open(nil, nonce, body[s.aead.NonceSize():], nil)
}

// Ack removes records up to and including throughSeq by compacting the log.
func (s *FileSpool) Ack(throughSeq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if throughSeq <= s.lastAcked {
		return
	}
	s.lastAcked = throughSeq
	if err := s.compactLocked(); err != nil {
		// Keep the cursor even if compaction fails; the next Ack retries.
		return
	}
	_ = s.saveMeta()
}

// compactLocked rewrites the log without records <= lastAcked.
func (s *FileSpool) compactLocked() error {
	keep := make([]recordMeta, 0, len(s.index))
	for _, m := range s.index {
		if m.Seq > s.lastAcked {
			keep = append(keep, m)
		}
	}
	tmp := s.logPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	src, err := os.Open(s.logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = f.Close()
			return os.Rename(tmp, s.logPath)
		}
		_ = f.Close()
		return err
	}
	defer src.Close()

	newIndex := make([]recordMeta, 0, len(keep))
	var offset int64
	for _, m := range keep {
		buf := make([]byte, recordHeader+int(m.Length))
		if _, err := src.ReadAt(buf, m.Offset); err != nil {
			continue
		}
		if _, err := f.Write(buf); err != nil {
			_ = f.Close()
			return err
		}
		newIndex = append(newIndex, recordMeta{Seq: m.Seq, Offset: offset, Length: m.Length})
		offset += int64(recordHeader) + int64(m.Length)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.logPath); err != nil {
		return err
	}
	s.index = newIndex
	return nil
}

// enforceLimitLocked evicts the oldest unacked records above the size limit.
func (s *FileSpool) enforceLimitLocked() {
	info, err := os.Stat(s.logPath)
	if err != nil || s.maxBytes <= 0 || info.Size() <= s.maxBytes {
		return
	}
	// Drop oldest ~10% of unacked records and count them.
	unacked := make([]recordMeta, 0, len(s.index))
	for _, m := range s.index {
		if m.Seq > s.lastAcked {
			unacked = append(unacked, m)
		}
	}
	dropCount := len(unacked) / 10
	if dropCount == 0 {
		dropCount = 1
	}
	if dropCount > len(unacked) {
		dropCount = len(unacked)
	}
	if dropCount == 0 {
		return
	}
	dropThrough := unacked[dropCount-1].Seq
	s.lastAcked = dropThrough
	s.dropped += uint64(dropCount)
	_ = s.compactLocked()
}

// Depth returns the number of unacked records.
func (s *FileSpool) Depth() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.index {
		if m.Seq > s.lastAcked {
			n++
		}
	}
	return n
}

// Dropped returns how many records were evicted by the size limit.
func (s *FileSpool) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int(s.dropped)
}

// LastAcked returns the highest acknowledged (or evicted) sequence.
func (s *FileSpool) LastAcked() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAcked
}

// NextSequence returns the next sequence to assign.
func (s *FileSpool) NextSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextSeq
}
