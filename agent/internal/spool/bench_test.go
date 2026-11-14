package spool

import (
	"bytes"
	"errors"
	"testing"
)

func BenchmarkFileSpoolAppendWithBacklog(b *testing.B) {
	s, err := OpenFileSpoolWithOptions(b.TempDir(), Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("z"), 512)
	for i := 0; i < 50000; i++ { // 建立积压，验证 append 不随积压变慢
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "appends/s")
}

func BenchmarkFileSpoolAckPerRecord(b *testing.B) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	const records = 1000
	payload := bytes.Repeat([]byte("y"), 128)
	for i := 0; i < records; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	s.mu.Lock()
	s.syncInterval = 0 // 关闭周期刷写，只测 ACK 自身写入
	s.mu.Unlock()
	mark := fs.writtenBytes()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Ack(uint64(i%records + 1)); err != nil && !errors.Is(err, ErrAckOutOfRange) {
			b.Fatal(err)
		}
	}
	written := fs.writtenBytes() - mark
	b.ReportMetric(float64(written)/float64(records*148), "write-amplification")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "acks/s")
}

func BenchmarkFileSpoolPendingBatch(b *testing.B) {
	s, err := OpenFileSpoolWithOptions(b.TempDir(), Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("p"), 256)
	for i := 0; i < 10000; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	const page = 256
	b.ReportAllocs()
	b.ResetTimer()
	records := 0
	for i := 0; i < b.N; i++ {
		after := uint64((i * page) % 10000)
		events, err := s.Pending(after, page)
		if err != nil {
			b.Fatal(err)
		}
		records += len(events)
	}
	b.ReportMetric(float64(records)/b.Elapsed().Seconds(), "records/s")
}

func BenchmarkFileSpoolReadBatch(b *testing.B) {
	s, err := OpenFileSpoolWithOptions(b.TempDir(), Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("q"), 4096)
	for i := 0; i < 10000; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	records := 0
	for i := 0; i < b.N; i++ {
		events, _, err := s.ReadBatch(0, 500, 1<<20)
		if err != nil {
			b.Fatal(err)
		}
		records += len(events)
	}
	b.ReportMetric(float64(records)/b.Elapsed().Seconds(), "records/s")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "batches/s")
}
