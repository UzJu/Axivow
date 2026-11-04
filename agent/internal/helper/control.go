package helper

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 本地控制队列：受 capability 保护的 loopback 通道，把少量控制命令交给
// bundle 插件轮询。它不是 Backend gRPC 控制面的替代，只用于已验证的本地
// 操作路径（当前只有 deepseek-harness 的单 Session 取消）。
const (
	controlMaxItems   = 64
	controlMaxBody    = 8 << 10
	controlMaxTTL     = 5 * time.Minute
	controlDefaultTTL = 60 * time.Second
	controlActionKill = "kill_session"
)

// ControlCommand is one queued local control command. Seq is helper-local and
// monotonic; CommandID makes retries idempotent.
type ControlCommand struct {
	Seq         int64  `json:"seq"`
	CommandID   string `json:"command_id"`
	Product     string `json:"product"`
	Action      string `json:"action"`
	SessionID   string `json:"session_id"`
	RunID       string `json:"run_id"`
	Reason      string `json:"reason,omitempty"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
}

type controlQueue struct {
	mu    sync.Mutex
	next  int64
	items []ControlCommand
	seen  map[string]int64
	now   func() time.Time
}

func newControlQueue() *controlQueue {
	return &controlQueue{seen: map[string]int64{}, now: time.Now}
}

type controlRequest struct {
	CommandID string `json:"command_id"`
	Action    string `json:"action"`
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id"`
	Reason    string `json:"reason"`
	TTLMS     int64  `json:"ttl_ms"`
}

// push validates and enqueues one command. Duplicate command ids return the
// original seq; malformed or unsupported requests are rejected.
func (q *controlQueue) push(product string, req controlRequest) (ControlCommand, error) {
	if strings.TrimSpace(req.CommandID) == "" || len(req.CommandID) > 128 {
		return ControlCommand{}, errors.New("command_id 必填且不超过 128 字符")
	}
	if req.Action != controlActionKill {
		return ControlCommand{}, errors.New("不支持的控制动作")
	}
	if strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.RunID) == "" {
		return ControlCommand{}, errors.New("kill_session 必须同时给出 session_id 与 run_id")
	}
	ttl := time.Duration(req.TTLMS) * time.Millisecond
	if ttl <= 0 {
		ttl = controlDefaultTTL
	}
	if ttl > controlMaxTTL {
		ttl = controlMaxTTL
	}
	reason := strings.TrimSpace(req.Reason)
	if len(reason) > 200 {
		reason = reason[:200]
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.pruneLocked()
	if seq, ok := q.seen[req.CommandID]; ok {
		return q.findLocked(seq), nil
	}
	if len(q.items) >= controlMaxItems {
		// 队列满时丢弃最旧命令；调用方可通过 GET 观察不到该 command_id。
		q.items = q.items[1:]
	}
	q.next++
	cmd := ControlCommand{
		Seq: q.next, CommandID: req.CommandID, Product: product,
		Action: req.Action, SessionID: req.SessionID, RunID: req.RunID,
		Reason: reason, ExpiresAtMS: q.now().Add(ttl).UnixMilli(),
	}
	q.items = append(q.items, cmd)
	q.seen[req.CommandID] = cmd.Seq
	return cmd, nil
}

func (q *controlQueue) since(product string, seq int64) ([]ControlCommand, int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pruneLocked()
	out := make([]ControlCommand, 0, len(q.items))
	next := seq
	for _, item := range q.items {
		if item.Seq <= seq || item.Product != product {
			continue
		}
		out = append(out, item)
		if item.Seq > next {
			next = item.Seq
		}
	}
	return out, next
}

func (q *controlQueue) pruneLocked() {
	now := q.now().UnixMilli()
	kept := q.items[:0]
	for _, item := range q.items {
		if item.ExpiresAtMS > now {
			kept = append(kept, item)
		}
	}
	q.items = kept
	for id, seq := range q.seen {
		found := false
		for _, item := range q.items {
			if item.Seq == seq {
				found = true
				break
			}
		}
		if !found {
			delete(q.seen, id)
		}
	}
}

func (q *controlQueue) findLocked(seq int64) ControlCommand {
	for _, item := range q.items {
		if item.Seq == seq {
			return item
		}
	}
	return ControlCommand{Seq: seq}
}

// handleControl serves the local control queue. POST enqueues; GET polls
// commands after ?since=. Both require the helper capability.
func (s *Server) handleControl(w http.ResponseWriter, r *http.Request, opts Options) {
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	// 当前只有 deepseek-harness 的 bundle 实现了控制队列轮询；其他产品不得
	// 因为命令被受理就被误认为支持取消。
	if string(product) != "deepseek-harness" {
		http.Error(w, "该产品不支持本地控制命令", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPost:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, controlMaxBody))
		if err != nil {
			http.Error(w, "控制命令格式无效", http.StatusBadRequest)
			return
		}
		var req controlRequest
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "控制命令格式无效", http.StatusBadRequest)
			return
		}
		cmd, err := s.control.push(string(product), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(cmd)
	case http.MethodGet:
		var since int64
		if raw := r.URL.Query().Get("since"); raw != "" {
			parsed, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || parsed < 0 {
				http.Error(w, "since 无效", http.StatusBadRequest)
				return
			}
			since = parsed
		}
		commands, next := s.control.since(string(product), since)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"commands": commands, "next": next})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
