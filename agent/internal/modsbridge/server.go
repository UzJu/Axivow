package modsbridge

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MaxModsBodyBytes 是单个 Mods 事件 body 的硬上限（1 MiB）。
const MaxModsBodyBytes int64 = 1 << 20

// DefaultQueueMaxBytes 是 Mods 事件队列的总字节上限（32 MiB）。条数上限
// 仍在，作为兜底；字节上限防止大量接近 1 MiB 的事件把内存推到几十 MiB。
const DefaultQueueMaxBytes int64 = 32 << 20

const (
	capabilityHeader    = "x-axivow-capability"
	authorizationHeader = "Authorization"
	// eventQueueSize 是 Sink 异步队列容量；队列满时桥接返回 503，
	// 不阻塞 Mods runtime。高频工具事件可能在一秒内成批到达，容量过小会
	// 直接把观察事件丢弃。
	eventQueueSize = 512
)

// Options 配置 loopback 桥接。
type Options struct {
	// Addr 是监听地址，只允许 loopback。空值等价于 127.0.0.1:0（系统分配端口）。
	Addr string
	// Capability 是 Mods 插件必须携带的短期随机能力；空值时自动生成。
	Capability string
	// MaxBodyBytes 是单个事件 body 上限；<=0 或超过 1 MiB 时使用 1 MiB。
	MaxBodyBytes int64
	// QueueMaxBytes 是队列中尚未处理事件的总字节上限；<=0 时使用
	// DefaultQueueMaxBytes（32 MiB）。超限入队返回 503 并计入
	// Stats.RejectedQueueBytes。
	QueueMaxBytes int64
	// Sink 接收已验证的事件名与原始 JSON payload。它在独立 worker 中调用，
	// 必须快速返回；桥接不因 Sink 阻塞 Mods runtime。
	Sink func(event string, payload []byte)
	// Explain 为 http.fetch 失败提供本地归因：判断目标主机是否被当前出口
	// 策略阻断。nil 表示不提供该能力（旧装配或测试）。
	Explain func(ExplainRequest) ExplainResult
}

// ExplainRequest 是插件对一次失败请求的归因查询。Host 必填；Port 和
// Product 可选，仅用于更精确地匹配策略规则。
type ExplainRequest struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Product string `json:"product"`
}

// ExplainResult 说明策略是否要求阻断该主机以及执行层是否真的生效。
// 插件只能在 Blocked && Enforced 时把失败表述为 Axivow 拦截。Message 是
// 策略配置的拦截文案；为空时插件回退到内置文案（兼容旧 Agent）。
type ExplainResult struct {
	Blocked  bool   `json:"blocked"`
	Enforced bool   `json:"enforced"`
	RuleID   string `json:"rule_id,omitempty"`
	Message  string `json:"message,omitempty"`
}

type event struct {
	name    string
	payload []byte
}

// Stats 是桥接请求与丢弃计数快照，用于观察高频事件、队列满和拒绝原因。
type Stats struct {
	Accepted             uint64
	RejectedMethod       uint64
	RejectedUnauthorised uint64
	RejectedUnknownEvent uint64
	RejectedBodyTooLarge uint64
	RejectedBadBody      uint64
	RejectedQueueFull    uint64
	// RejectedQueueBytes 是因队列总字节预算超限而被拒绝的请求数。
	RejectedQueueBytes uint64
	RejectedClosed     uint64
}

// Server 是运行中的 loopback 桥接。
type Server struct {
	ln            net.Listener
	http          *http.Server
	url           string
	capability    string
	maxBody       int64
	maxQueueBytes int64
	sink          func(event string, payload []byte)
	explain       func(ExplainRequest) ExplainResult

	queue     chan event
	queueSize atomic.Int64
	done      chan struct{}
	wg        sync.WaitGroup

	accepted             atomic.Uint64
	rejectedMethod       atomic.Uint64
	rejectedUnauthorised atomic.Uint64
	rejectedUnknownEvent atomic.Uint64
	rejectedBodyTooLarge atomic.Uint64
	rejectedBadBody      atomic.Uint64
	rejectedQueueFull    atomic.Uint64
	rejectedQueueBytes   atomic.Uint64
	rejectedClosed       atomic.Uint64

	closeOnce sync.Once
	closeErr  error

	serveMu  sync.Mutex
	serveErr error
}

// Stats 返回当前请求与丢弃计数；计数只增不减，供健康检查或日志采样。
func (s *Server) Stats() Stats {
	return Stats{
		Accepted:             s.accepted.Load(),
		RejectedMethod:       s.rejectedMethod.Load(),
		RejectedUnauthorised: s.rejectedUnauthorised.Load(),
		RejectedUnknownEvent: s.rejectedUnknownEvent.Load(),
		RejectedBodyTooLarge: s.rejectedBodyTooLarge.Load(),
		RejectedBadBody:      s.rejectedBadBody.Load(),
		RejectedQueueFull:    s.rejectedQueueFull.Load(),
		RejectedQueueBytes:   s.rejectedQueueBytes.Load(),
		RejectedClosed:       s.rejectedClosed.Load(),
	}
}

// Start 启动只绑定 loopback 的 HTTP 桥接。端口为 0 时由系统分配，
// URL 返回实际地址。调用方必须调用 Close 释放监听和 worker。
func Start(opts Options) (*Server, error) {
	addr, err := normaliseAddr(opts.Addr)
	if err != nil {
		return nil, err
	}
	capability := strings.TrimSpace(opts.Capability)
	if capability == "" {
		capability, err = newCapability()
		if err != nil {
			return nil, fmt.Errorf("生成 Mods bridge capability: %w", err)
		}
	}
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 || maxBody > MaxModsBodyBytes {
		maxBody = MaxModsBodyBytes
	}
	maxQueueBytes := opts.QueueMaxBytes
	if maxQueueBytes <= 0 {
		maxQueueBytes = DefaultQueueMaxBytes
	}
	sink := opts.Sink
	if sink == nil {
		sink = func(string, []byte) {}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("监听 Mods bridge %s: %w", addr, err)
	}
	// 双保险：即使 Addr 解析异常，也不允许把桥接暴露到非 loopback。
	if !isLoopbackHost(listenerHost(ln.Addr().String())) {
		ln.Close()
		return nil, fmt.Errorf("Mods bridge 拒绝绑定非 loopback 地址 %s", ln.Addr())
	}

	s := &Server{
		ln:            ln,
		url:           "http://" + ln.Addr().String() + ModsPath,
		capability:    capability,
		maxBody:       maxBody,
		maxQueueBytes: maxQueueBytes,
		sink:          sink,
		explain:       opts.Explain,
		queue:         make(chan event, eventQueueSize),
		done:          make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc(ModsPath+"/explain", s.handleExplain)
	mux.HandleFunc(ModsPath+"/", s.handleEvent)
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       2 * time.Second,
		WriteTimeout:      2 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}

	s.wg.Add(1)
	go s.worker()
	go func() {
		err := s.http.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.serveMu.Lock()
			s.serveErr = err
			s.serveMu.Unlock()
		}
	}()
	return s, nil
}

// URL 返回事件基地址，形如 http://127.0.0.1:<port>/v1/mods。
func (s *Server) URL() string { return s.url }

// Capability 返回 Mods 插件必须携带的能力值。
func (s *Server) Capability() string { return s.capability }

// SaveState 把当前实际 URL 和 capability 持久化到 state 文件，供 install 读取。
func (s *Server) SaveState(path string) error {
	return SaveState(path, State{URL: s.URL(), Capability: s.Capability()})
}

// Close 停止接收新事件并等待 Sink worker 退出。队列中尚未处理的事件会被丢弃：
// 它们是观察型事件，关闭不应被未上报数据阻塞。
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.http.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.closeErr = errors.Join(s.closeErr, err)
		}
		close(s.done)
		s.serveMu.Lock()
		if s.serveErr != nil {
			s.closeErr = errors.Join(s.closeErr, s.serveErr)
		}
		s.serveMu.Unlock()
	})
	s.wg.Wait()
	return s.closeErr
}

func (s *Server) worker() {
	defer s.wg.Done()
	for {
		select {
		case <-s.done:
			return
		case ev := <-s.queue:
			// 同步处理后再减字节：Sink 慢（例如 DLP）时处理中也占用预算，
			// 避免「队列空闲但内存仍被未完成事件占满」的假象。
			s.invokeSink(ev)
			s.queueSize.Add(-int64(len(ev.payload)))
		}
	}
}

func (s *Server) invokeSink(ev event) {
	// Sink 属于 Agent 内部实现；单个事件处理 panic 不应终止桥接。
	defer func() { _ = recover() }()
	s.sink(ev.name, ev.payload)
}

// maxExplainBodyBytes 是归因查询 body 的上限；请求只含主机与产品标识。
const maxExplainBodyBytes = 4 << 10

// handleExplain 为插件提供失败归因：目标主机是否被当前出口策略阻断、执行
// 层是否生效。它与事件上报共用 capability 鉴权，只读、不入队。
func (s *Server) handleExplain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.rejectedMethod.Add(1)
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Mods bridge explain 只接受 POST", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		s.rejectedUnauthorised.Add(1)
		w.Header().Set("WWW-Authenticate", `Bearer realm="axivow-mods-bridge"`)
		http.Error(w, "缺少或无效的 Mods capability", http.StatusUnauthorized)
		return
	}
	if s.explain == nil {
		http.Error(w, "当前 Agent 不支持出口归因", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxExplainBodyBytes))
	if err != nil {
		s.rejectedBodyTooLarge.Add(1)
		http.Error(w, "请求体过大或不可读", http.StatusBadRequest)
		return
	}
	var req ExplainRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.rejectedBadBody.Add(1)
		http.Error(w, "请求体不是有效 JSON", http.StatusBadRequest)
		return
	}
	req.Host = strings.TrimSpace(req.Host)
	if req.Host == "" || len(req.Host) > 255 {
		s.rejectedBadBody.Add(1)
		http.Error(w, "host 缺失或过长", http.StatusBadRequest)
		return
	}
	if req.Port < 0 || req.Port > 65535 {
		req.Port = 0
	}
	result := s.explain(req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.rejectedMethod.Add(1)
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Mods bridge 只接受 POST", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		s.rejectedUnauthorised.Add(1)
		w.Header().Set("WWW-Authenticate", `Bearer realm="axivow-mods-bridge"`)
		http.Error(w, "缺少或无效的 Mods capability", http.StatusUnauthorized)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, ModsPath+"/")
	if name == "" || strings.Contains(name, "/") {
		s.rejectedUnknownEvent.Add(1)
		http.Error(w, "未知 Mods 事件路由", http.StatusNotFound)
		return
	}
	if !IsKnownEvent(name) {
		s.rejectedUnknownEvent.Add(1)
		http.Error(w, "未知 Mods 事件: "+name, http.StatusNotFound)
		return
	}

	body := http.MaxBytesReader(w, r.Body, s.maxBody)
	payload, err := io.ReadAll(body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.rejectedBodyTooLarge.Add(1)
			http.Error(w, fmt.Sprintf("Mods 事件 body 超过 %d 字节", s.maxBody), http.StatusRequestEntityTooLarge)
			return
		}
		s.rejectedBadBody.Add(1)
		http.Error(w, "读取 Mods 事件 body 失败", http.StatusInternalServerError)
		return
	}
	if len(payload) == 0 {
		payload = []byte("{}")
	} else if !json.Valid(payload) {
		s.rejectedBadBody.Add(1)
		http.Error(w, "Mods 事件 body 必须是合法 JSON", http.StatusBadRequest)
		return
	}

	size := int64(len(payload))
	if !s.reserveQueueBytes(size) {
		s.rejectedQueueBytes.Add(1)
		s.rejectedQueueFull.Add(1)
		http.Error(w, "Mods bridge 队列字节预算已满", http.StatusServiceUnavailable)
		return
	}
	select {
	case s.queue <- event{name: name, payload: payload}:
		s.accepted.Add(1)
		w.WriteHeader(http.StatusAccepted)
	case <-s.done:
		s.queueSize.Add(-size)
		s.rejectedClosed.Add(1)
		http.Error(w, "Mods bridge 已关闭", http.StatusServiceUnavailable)
	default:
		s.queueSize.Add(-size)
		s.rejectedQueueFull.Add(1)
		http.Error(w, "Mods bridge 事件队列已满", http.StatusServiceUnavailable)
	}
}

// reserveQueueBytes 以 CAS 预占队列字节预算，避免并发请求同时通过检查而
// 超出总上限。返回 false 表示预算不足，调用方必须返回 503。
func (s *Server) reserveQueueBytes(n int64) bool {
	for {
		cur := s.queueSize.Load()
		if cur+n > s.maxQueueBytes {
			return false
		}
		if s.queueSize.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

func (s *Server) authorised(r *http.Request) bool {
	if v := strings.TrimSpace(r.Header.Get(capabilityHeader)); v != "" {
		if subtle.ConstantTimeCompare([]byte(v), []byte(s.capability)) == 1 {
			return true
		}
	}
	if v := r.Header.Get(authorizationHeader); v != "" {
		const prefix = "bearer "
		if len(v) > len(prefix) && strings.EqualFold(v[:len(prefix)], prefix) {
			token := strings.TrimSpace(v[len(prefix):])
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.capability)) == 1 {
				return true
			}
		}
	}
	return false
}

func normaliseAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return net.JoinHostPort("127.0.0.1", "0"), nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// 允许只给端口号，例如 "47827"。
		if n, convErr := strconv.Atoi(addr); convErr == nil && n >= 0 && n <= 65535 {
			return net.JoinHostPort("127.0.0.1", addr), nil
		}
		return "", fmt.Errorf("无效的 Mods bridge 监听地址 %q: %w", addr, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if !isLoopbackHost(host) {
		return "", fmt.Errorf("Mods bridge 只允许绑定 loopback，收到 %q", addr)
	}
	if port == "" {
		port = "0"
	}
	return net.JoinHostPort(host, port), nil
}

func listenerHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
