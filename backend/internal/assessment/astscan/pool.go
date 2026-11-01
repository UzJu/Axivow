package astscan

import (
	"context"
	"sync"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// parserPool 是固定大小的 tree-sitter Parser 池。Parser 在分析之间复用，
// 每次分析结束时释放；Close 后不再接受新的分析。
type parserPool struct {
	slots chan *ts.Parser

	mu     sync.Mutex
	closed bool
}

func newParserPool(size int) *parserPool {
	p := &parserPool{slots: make(chan *ts.Parser, size)}
	for i := 0; i < size; i++ {
		p.slots <- ts.NewParser()
	}
	return p
}

// acquire 获取一个 Parser；池满时等待 context 或返回取消错误。
func (p *parserPool) acquire(ctx context.Context) (*ts.Parser, error) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return nil, context.Canceled
	}
	select {
	case parser := <-p.slots:
		return parser, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// release 归还 Parser。池已关闭时直接释放底层 C 资源。
func (p *parserPool) release(parser *ts.Parser) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		parser.Close()
		return
	}
	p.slots <- parser
}

// close 关闭池中所有 Parser；调用方必须保证没有进行中的分析。
func (p *parserPool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	close(p.slots)
	for parser := range p.slots {
		parser.Close()
	}
}
