// Package fakellm 提供一个进程内、确定性的假模型端点，供测试驱动真实的
// Claude Code、Codex 等 CLI。
//
// 服务同时实现三种协议：
//   - Anthropic Messages：POST /v1/messages（SSE 流式）与
//     POST /v1/messages/count_tokens；
//   - OpenAI Responses：POST /v1/responses（SSE 流式）；
//   - OpenAI Chat Completions：POST /v1/chat/completions（流式与非流式）。
//
// 回复内容由 Script 决定：Anthropic 与 OpenAI 各自按请求序号轮流取 Turns
// 中的回合，互不干扰。服务只监听 127.0.0.1 的随机端口，除测试断言所需的
// 请求记录外不产生任何副作用；其他路径一律返回 404。
package fakellm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	// defaultModel 是 Script.Model 为空时响应中报告的模型名。
	defaultModel = "claude-sonnet-5"

	// fakeCreatedAt 是 OpenAI 响应中固定的 created_at，保证输出完全确定。
	fakeCreatedAt int64 = 1700000000

	// maxBodyBytes 限制单个请求体大小，避免异常客户端占用过多内存。
	maxBodyBytes = 16 << 20
)

// ToolCall 描述一个工具调用回合。
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
	// Namespace 非空时以 OpenAI Responses 命名空间工具的形式调用，
	// 例如 Codex 的 multi_agent_v1.spawn_agent。
	Namespace string
}

// Turn 描述脚本中的一个模型回合。
type Turn struct {
	// Text 是文本回复；与 Tool 同时设置时，文本块先于工具块输出。
	Text string
	// Tool 非空时产生工具调用块。
	Tool *ToolCall
	// StopReason 为空时按协议取默认值：Anthropic 工具回合用 "tool_use"、
	// 文本回合用 "end_turn"；Chat Completions 工具回合用 "tool_calls"、
	// 文本回合用 "stop"。显式设置时原样写入。
	StopReason string
	// StatusCode >= 400 时直接返回错误响应，不写 SSE。
	StatusCode int
	// Delay 是相邻流式事件之间的等待时间；为 0 时立即写出。
	Delay time.Duration
}

// Script 是假模型的回复脚本。
type Script struct {
	// Model 是响应中报告的模型名，默认 "claude-sonnet-5"。
	Model string
	// Turns 按该协议收到的请求序号取模选取；为空则返回空文本回合。
	Turns []Turn
	// SelectTool optionally adapts the scripted tool call to the tools in an
	// OpenAI Responses request. It must return a tool without mutating input.
	SelectTool func(request []byte, tool ToolCall) ToolCall
	// SelectTurn optionally chooses a turn from the request body instead of
	// the protocol sequence. Return ok=false to fall back to Turns. Clients may
	// issue auxiliary requests (titles, permission explanations) that would
	// otherwise shift sequence-based scripts and spin a tool turn forever.
	SelectTurn func(request []byte, seq int) (turn Turn, ok bool)
}

// Request 记录一次收到的请求。
type Request struct {
	Path   string
	Body   []byte
	Header http.Header
	At     time.Time
}

// Server 是一个运行中的假模型服务。
type Server struct {
	httpServer *http.Server
	url        string
	model      string
	turns      []Turn
	selectTool func(request []byte, tool ToolCall) ToolCall
	selectTurn func(request []byte, seq int) (Turn, bool)

	mu           sync.Mutex
	requests     []Request
	anthropicSeq int
	openAISeq    int

	closeOnce sync.Once
}

// Start 在 127.0.0.1 的随机端口启动假模型服务。
func Start(s Script) (*Server, error) {
	model := s.Model
	if model == "" {
		model = defaultModel
	}
	srv := &Server{
		model: model,
		// 复制回合切片，避免调用方后续修改影响服务行为。
		turns:      append([]Turn(nil), s.Turns...),
		selectTool: s.SelectTool,
		selectTurn: s.SelectTurn,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", srv.handle)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("fakellm: 监听 127.0.0.1 失败: %w", err)
	}
	srv.url = "http://" + ln.Addr().String()
	srv.httpServer = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		// Close 之后 Serve 返回 ErrServerClosed，这里无需再处理。
		_ = srv.httpServer.Serve(ln)
	}()
	return srv, nil
}

// URL 返回服务根地址，例如 "http://127.0.0.1:54321"，不带结尾斜杠。
func (s *Server) URL() string { return s.url }

// Close 关闭服务；重复调用安全。
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		_ = s.httpServer.Close()
	})
}

// Requests 返回迄今收到的请求快照；每次调用都返回独立副本。
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.requests))
	for i, r := range s.requests {
		out[i] = Request{
			Path:   r.Path,
			Body:   append([]byte(nil), r.Body...),
			Header: r.Header.Clone(),
			At:     r.At,
		}
	}
	return out
}

// handle 读取并记录请求体，再按路径分发到具体协议。
func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "fakellm: 读取请求体失败", http.StatusBadRequest)
		return
	}
	s.record(r, body)

	switch r.URL.Path {
	case "/v1/messages", "/v1/messages/count_tokens", "/v1/responses", "/v1/chat/completions":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "fakellm: 仅支持 POST", http.StatusMethodNotAllowed)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}

	switch r.URL.Path {
	case "/v1/messages":
		s.anthropicMessages(w, body)
	case "/v1/messages/count_tokens":
		s.anthropicCountTokens(w, body)
	case "/v1/responses":
		s.openAIResponses(w, body)
	case "/v1/chat/completions":
		s.openAIChatCompletions(w, body)
	}
}

func (s *Server) record(r *http.Request, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Request{
		Path:   r.URL.Path,
		Body:   append([]byte(nil), body...),
		Header: r.Header.Clone(),
		At:     time.Now(),
	})
}

type protocol int

const (
	protocolAnthropic protocol = iota
	protocolOpenAI
)

// nextTurn 取得本协议的下一个脚本回合并推进该协议独立的请求计数。
func (s *Server) nextTurn(p protocol, request []byte) (Turn, int) {
	s.mu.Lock()
	var seq int
	if p == protocolOpenAI {
		seq = s.openAISeq
		s.openAISeq++
	} else {
		seq = s.anthropicSeq
		s.anthropicSeq++
	}
	s.mu.Unlock()
	if s.selectTurn != nil {
		if turn, ok := s.selectTurn(request, seq); ok {
			return turn, seq
		}
	}
	if len(s.turns) == 0 {
		return Turn{}, seq
	}
	return s.turns[seq%len(s.turns)], seq
}

// sseWriter 按需写出 SSE 事件并刷新响应。
type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
	delay   time.Duration
}

func newSSEWriter(w http.ResponseWriter, delay time.Duration) *sseWriter {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	f, _ := w.(http.Flusher)
	return &sseWriter{w: w, flusher: f, delay: delay}
}

// event 写入一条带可选事件名的 SSE 消息。
func (s *sseWriter) event(name string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	s.wait()
	if name == "" {
		_, err = fmt.Fprintf(s.w, "data: %s\n\n", b)
	} else {
		_, err = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, b)
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return err
}

// raw 写入一条不经 JSON 编码的 SSE data 行，例如 "[DONE]"。
func (s *sseWriter) raw(data string) error {
	s.wait()
	_, err := fmt.Fprintf(s.w, "data: %s\n\n", data)
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return err
}

func (s *sseWriter) wait() {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
}

// anthropicMessages 输出 Anthropic Messages 的 SSE 流。
func (s *Server) anthropicMessages(w http.ResponseWriter, body []byte) {
	turn, seq := s.nextTurn(protocolAnthropic, body)
	if turn.StatusCode >= 400 {
		writeAnthropicError(w, turn.StatusCode)
		return
	}

	stopReason := turn.StopReason
	if stopReason == "" {
		if turn.Tool != nil {
			stopReason = "tool_use"
		} else {
			stopReason = "end_turn"
		}
	}

	sw := newSSEWriter(w, turn.Delay)
	inputTokens := estimateTokens(body)
	outputTokens := estimateTokens([]byte(turn.Text))
	if turn.Tool != nil {
		outputTokens += estimateTokens(toolInput(turn.Tool))
	}

	if err := sw.event("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            fmt.Sprintf("msg_fakellm_%d", seq+1),
			"type":          "message",
			"role":          "assistant",
			"model":         s.model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  inputTokens,
				"output_tokens": 0,
			},
		},
	}); err != nil {
		return
	}

	index := 0
	// 没有工具调用时始终输出文本块（允许为空），保证消息内容不为空。
	if turn.Text != "" || turn.Tool == nil {
		if err := writeAnthropicTextBlock(sw, index, turn.Text); err != nil {
			return
		}
		index++
	}
	if turn.Tool != nil {
		if err := writeAnthropicToolBlock(sw, index, turn.Tool, seq); err != nil {
			return
		}
	}

	_ = sw.event("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": outputTokens},
	})
	_ = sw.event("message_stop", map[string]any{"type": "message_stop"})
}

func writeAnthropicTextBlock(sw *sseWriter, index int, text string) error {
	if err := sw.event("content_block_start", map[string]any{
		"type":          "content_block_start",
		"index":         index,
		"content_block": map[string]any{"type": "text", "text": ""},
	}); err != nil {
		return err
	}
	if text != "" {
		if err := sw.event("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": index,
			"delta": map[string]any{"type": "text_delta", "text": text},
		}); err != nil {
			return err
		}
	}
	return sw.event("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": index,
	})
}

func writeAnthropicToolBlock(sw *sseWriter, index int, tool *ToolCall, seq int) error {
	id := tool.ID
	if id == "" {
		id = fmt.Sprintf("toolu_fakellm_%d", seq+1)
	}
	if err := sw.event("content_block_start", map[string]any{
		"type":  "content_block_start",
		"index": index,
		"content_block": map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  tool.Name,
			"input": map[string]any{},
		},
	}); err != nil {
		return err
	}
	if err := sw.event("content_block_delta", map[string]any{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]any{
			"type":         "input_json_delta",
			"partial_json": string(toolInput(tool)),
		},
	}); err != nil {
		return err
	}
	return sw.event("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": index,
	})
}

// anthropicCountTokens 返回确定性的 token 估算，不推进脚本回合。
func (s *Server) anthropicCountTokens(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"input_tokens": estimateTokens(body)})
}

// openAIResponses 输出 OpenAI Responses 的 SSE 流。
func (s *Server) openAIResponses(w http.ResponseWriter, body []byte) {
	turn, seq := s.nextTurn(protocolOpenAI, body)
	if turn.StatusCode >= 400 {
		writeOpenAIError(w, turn.StatusCode)
		return
	}
	if turn.Tool != nil && s.selectTool != nil {
		tool := s.selectTool(body, *turn.Tool)
		turn.Tool = &tool
	}

	sw := newSSEWriter(w, turn.Delay)
	respID := fmt.Sprintf("resp_fakellm_%d", seq+1)
	inputTokens := estimateTokens(body)
	outputTokens := estimateTokens([]byte(turn.Text))
	if turn.Tool != nil {
		outputTokens += estimateTokens(toolInput(turn.Tool))
	}

	sequence := 0
	nextSeq := func() int {
		n := sequence
		sequence++
		return n
	}
	baseResponse := func(status string, output []any) map[string]any {
		return map[string]any{
			"id":         respID,
			"object":     "response",
			"created_at": fakeCreatedAt,
			"status":     status,
			"model":      s.model,
			"output":     output,
		}
	}

	if err := sw.event("response.created", map[string]any{
		"type":            "response.created",
		"sequence_number": nextSeq(),
		"response":        baseResponse("in_progress", []any{}),
	}); err != nil {
		return
	}

	var output []any
	outputIndex := 0
	if turn.Text != "" || turn.Tool == nil {
		item, err := writeResponsesMessage(sw, nextSeq, outputIndex, fmt.Sprintf("msg_fakellm_%d", seq+1), turn.Text)
		if err != nil {
			return
		}
		output = append(output, item)
		outputIndex++
	}
	if turn.Tool != nil {
		item, err := writeResponsesFunctionCall(sw, nextSeq, outputIndex, fmt.Sprintf("fc_fakellm_%d", seq+1), turn.Tool, seq)
		if err != nil {
			return
		}
		output = append(output, item)
	}

	completed := baseResponse("completed", output)
	completed["usage"] = map[string]any{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"total_tokens":  inputTokens + outputTokens,
	}
	_ = sw.event("response.completed", map[string]any{
		"type":            "response.completed",
		"sequence_number": nextSeq(),
		"response":        completed,
	})
}

// writeResponsesMessage 输出一个 message 类型的 output item 及其文本事件。
func writeResponsesMessage(sw *sseWriter, nextSeq func() int, outputIndex int, itemID, text string) (any, error) {
	if err := sw.event("response.output_item.added", map[string]any{
		"type":            "response.output_item.added",
		"sequence_number": nextSeq(),
		"output_index":    outputIndex,
		"item": map[string]any{
			"id":      itemID,
			"type":    "message",
			"status":  "in_progress",
			"role":    "assistant",
			"content": []any{},
		},
	}); err != nil {
		return nil, err
	}
	if err := sw.event("response.content_part.added", map[string]any{
		"type":            "response.content_part.added",
		"sequence_number": nextSeq(),
		"item_id":         itemID,
		"output_index":    outputIndex,
		"content_index":   0,
		"part": map[string]any{
			"type":        "output_text",
			"text":        "",
			"annotations": []any{},
		},
	}); err != nil {
		return nil, err
	}
	if text != "" {
		if err := sw.event("response.output_text.delta", map[string]any{
			"type":            "response.output_text.delta",
			"sequence_number": nextSeq(),
			"item_id":         itemID,
			"output_index":    outputIndex,
			"content_index":   0,
			"delta":           text,
			"logprobs":        []any{},
		}); err != nil {
			return nil, err
		}
	}
	if err := sw.event("response.output_text.done", map[string]any{
		"type":            "response.output_text.done",
		"sequence_number": nextSeq(),
		"item_id":         itemID,
		"output_index":    outputIndex,
		"content_index":   0,
		"text":            text,
		"logprobs":        []any{},
	}); err != nil {
		return nil, err
	}
	part := map[string]any{
		"type":        "output_text",
		"text":        text,
		"annotations": []any{},
	}
	if err := sw.event("response.content_part.done", map[string]any{
		"type":            "response.content_part.done",
		"sequence_number": nextSeq(),
		"item_id":         itemID,
		"output_index":    outputIndex,
		"content_index":   0,
		"part":            part,
	}); err != nil {
		return nil, err
	}
	item := map[string]any{
		"id":      itemID,
		"type":    "message",
		"status":  "completed",
		"role":    "assistant",
		"content": []any{part},
	}
	if err := sw.event("response.output_item.done", map[string]any{
		"type":            "response.output_item.done",
		"sequence_number": nextSeq(),
		"output_index":    outputIndex,
		"item":            item,
	}); err != nil {
		return nil, err
	}
	return item, nil
}

// writeResponsesFunctionCall 输出一个 function_call 类型的 output item 及其参数事件。
func writeResponsesFunctionCall(sw *sseWriter, nextSeq func() int, outputIndex int, itemID string, tool *ToolCall, seq int) (any, error) {
	callID := openAIToolID(tool, seq)
	args := string(toolInput(tool))
	addedItem := map[string]any{
		"id":        itemID,
		"type":      "function_call",
		"status":    "in_progress",
		"arguments": "",
		"call_id":   callID,
		"name":      tool.Name,
	}
	if tool.Namespace != "" {
		addedItem["namespace"] = tool.Namespace
	}

	if err := sw.event("response.output_item.added", map[string]any{
		"type":            "response.output_item.added",
		"sequence_number": nextSeq(),
		"output_index":    outputIndex,
		"item":            addedItem,
	}); err != nil {
		return nil, err
	}
	if err := sw.event("response.function_call_arguments.delta", map[string]any{
		"type":            "response.function_call_arguments.delta",
		"sequence_number": nextSeq(),
		"item_id":         itemID,
		"output_index":    outputIndex,
		"delta":           args,
	}); err != nil {
		return nil, err
	}
	if err := sw.event("response.function_call_arguments.done", map[string]any{
		"type":            "response.function_call_arguments.done",
		"sequence_number": nextSeq(),
		"item_id":         itemID,
		"output_index":    outputIndex,
		"arguments":       args,
	}); err != nil {
		return nil, err
	}
	item := map[string]any{
		"id":        itemID,
		"type":      "function_call",
		"status":    "completed",
		"arguments": args,
		"call_id":   callID,
		"name":      tool.Name,
	}
	if tool.Namespace != "" {
		item["namespace"] = tool.Namespace
	}
	if err := sw.event("response.output_item.done", map[string]any{
		"type":            "response.output_item.done",
		"sequence_number": nextSeq(),
		"output_index":    outputIndex,
		"item":            item,
	}); err != nil {
		return nil, err
	}
	return item, nil
}

// openAIChatCompletions 输出 OpenAI Chat Completions 响应（流式或非流式）。
func (s *Server) openAIChatCompletions(w http.ResponseWriter, body []byte) {
	turn, seq := s.nextTurn(protocolOpenAI, body)
	if turn.StatusCode >= 400 {
		writeOpenAIError(w, turn.StatusCode)
		return
	}

	var req struct {
		Stream bool `json:"stream"`
	}
	// 解析失败时按非流式处理，便于错误脚本与简单客户端。
	_ = json.Unmarshal(body, &req)

	finishReason := turn.StopReason
	if finishReason == "" {
		if turn.Tool != nil {
			finishReason = "tool_calls"
		} else {
			finishReason = "stop"
		}
	}

	id := fmt.Sprintf("chatcmpl-fakellm_%d", seq+1)
	text := turn.Text
	var toolCalls []any
	if turn.Tool != nil {
		toolCalls = append(toolCalls, map[string]any{
			"id":   openAIToolID(turn.Tool, seq),
			"type": "function",
			"function": map[string]any{
				"name":      turn.Tool.Name,
				"arguments": string(toolInput(turn.Tool)),
			},
		})
	}

	inputTokens := estimateTokens(body)
	outputTokens := estimateTokens([]byte(text))
	if turn.Tool != nil {
		outputTokens += estimateTokens(toolInput(turn.Tool))
	}
	usage := map[string]any{
		"prompt_tokens":     inputTokens,
		"completion_tokens": outputTokens,
		"total_tokens":      inputTokens + outputTokens,
	}

	if !req.Stream {
		message := map[string]any{"role": "assistant"}
		switch {
		case text != "":
			message["content"] = text
		case turn.Tool != nil:
			message["content"] = nil
		default:
			message["content"] = ""
		}
		if toolCalls != nil {
			message["tool_calls"] = toolCalls
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      id,
			"object":  "chat.completion",
			"created": fakeCreatedAt,
			"model":   s.model,
			"choices": []any{map[string]any{
				"index":         0,
				"message":       message,
				"finish_reason": finishReason,
			}},
			"usage": usage,
		})
		return
	}

	sw := newSSEWriter(w, turn.Delay)
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": fakeCreatedAt,
			"model":   s.model,
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
	}

	// 先声明角色，与官方流式响应保持一致。
	if err := sw.event("", chunk(map[string]any{"role": "assistant", "content": ""}, nil)); err != nil {
		return
	}
	if text != "" {
		if err := sw.event("", chunk(map[string]any{"content": text}, nil)); err != nil {
			return
		}
	}
	if turn.Tool != nil {
		if err := sw.event("", chunk(map[string]any{"tool_calls": []any{map[string]any{
			"index": 0,
			"id":    openAIToolID(turn.Tool, seq),
			"type":  "function",
			"function": map[string]any{
				"name":      turn.Tool.Name,
				"arguments": "",
			},
		}}}, nil)); err != nil {
			return
		}
		if err := sw.event("", chunk(map[string]any{"tool_calls": []any{map[string]any{
			"index": 0,
			"function": map[string]any{
				"arguments": string(toolInput(turn.Tool)),
			},
		}}}, nil)); err != nil {
			return
		}
	}

	final := chunk(map[string]any{}, finishReason)
	final["usage"] = usage
	if err := sw.event("", final); err != nil {
		return
	}
	_ = sw.raw("[DONE]")
}

// toolInput 返回工具参数 JSON；未提供时退化为空对象。
func toolInput(tool *ToolCall) json.RawMessage {
	if len(bytes.TrimSpace(tool.Input)) == 0 {
		return json.RawMessage(`{}`)
	}
	return tool.Input
}

// openAIToolID 返回工具调用 ID；未提供时按请求序号生成稳定 ID。
func openAIToolID(tool *ToolCall, seq int) string {
	if tool.ID != "" {
		return tool.ID
	}
	return fmt.Sprintf("call_fakellm_%d", seq+1)
}

// estimateTokens 基于字节数给出确定性的 token 估算，仅用于填充协议字段。
func estimateTokens(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	return (len(b) + 3) / 4
}

func writeAnthropicError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    anthropicErrorType(status),
			"message": "fakellm: scripted error",
		},
	})
}

func anthropicErrorType(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "api_error"
	default:
		return "invalid_request_error"
	}
}

func writeOpenAIError(w http.ResponseWriter, status int) {
	errType := "invalid_request_error"
	if status >= 500 {
		errType = "server_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": "fakellm: scripted error",
			"type":    errType,
			"param":   nil,
			"code":    nil,
		},
	})
}
