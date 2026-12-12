// fakellm 自身测试：用真实 HTTP 请求验证三种协议的 SSE 事件、脚本切换与
// 请求记录，不依赖任何外部进程或模型服务。
package fakellm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// sseEvent 是解析后的一条 SSE 消息。
type sseEvent struct {
	Event string
	Data  string
}

func startServer(t *testing.T, script Script) *Server {
	t.Helper()
	srv, err := Start(script)
	if err != nil {
		t.Fatalf("启动 fakellm 失败: %v", err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func postJSON(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s 失败: %v", url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func parseSSE(t *testing.T, r io.Reader) []sseEvent {
	t.Helper()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var (
		events []sseEvent
		name   string
		data   []string
	)
	flush := func() {
		if name == "" && len(data) == 0 {
			return
		}
		events = append(events, sseEvent{Event: name, Data: strings.Join(data, "\n")})
		name = ""
		data = nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			value := strings.TrimPrefix(line, "data:")
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("读取 SSE 失败: %v", err)
	}
	flush()
	return events
}

func decodeEvent(t *testing.T, ev sseEvent, v any) {
	t.Helper()
	if ev.Data == "" {
		t.Fatalf("事件 %q 没有 data", ev.Event)
	}
	if err := json.Unmarshal([]byte(ev.Data), v); err != nil {
		t.Fatalf("解析事件 %q 失败: %v\n%s", ev.Event, err, ev.Data)
	}
}

func eventTypes(events []sseEvent) []string {
	types := make([]string, len(events))
	for i, ev := range events {
		types[i] = ev.Event
	}
	return types
}

// anthropicStopReason 从 message_delta 事件中取 stop_reason。
func anthropicStopReason(t *testing.T, events []sseEvent) string {
	t.Helper()
	for _, ev := range events {
		if ev.Event != "message_delta" {
			continue
		}
		var delta struct {
			Delta struct {
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
		}
		decodeEvent(t, ev, &delta)
		return delta.Delta.StopReason
	}
	t.Fatal("没有 message_delta 事件")
	return ""
}

// anthropicText 汇总所有 text_delta 的文本。
func anthropicText(t *testing.T, events []sseEvent) string {
	t.Helper()
	var b strings.Builder
	for _, ev := range events {
		if ev.Event != "content_block_delta" {
			continue
		}
		var delta struct {
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		decodeEvent(t, ev, &delta)
		if delta.Delta.Type == "text_delta" {
			b.WriteString(delta.Delta.Text)
		}
	}
	return b.String()
}

func TestAnthropicTextTurn(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{Text: "你好，世界"}}})
	resp := postJSON(t, srv.URL()+"/v1/messages",
		`{"model":"claude-sonnet-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q，期望 text/event-stream", ct)
	}

	events := parseSSE(t, resp.Body)
	want := []string{
		"message_start",
		"content_block_start",
		"content_block_delta",
		"content_block_stop",
		"message_delta",
		"message_stop",
	}
	if got := eventTypes(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件顺序 = %v，期望 %v", got, want)
	}

	var start struct {
		Message struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Role  string `json:"role"`
			Model string `json:"model"`
			Usage struct {
				InputTokens int `json:"input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	decodeEvent(t, events[0], &start)
	if start.Message.ID == "" || start.Message.Type != "message" || start.Message.Role != "assistant" {
		t.Fatalf("message_start 字段异常: %+v", start.Message)
	}
	if start.Message.Model != "claude-sonnet-5" {
		t.Fatalf("model = %q，期望默认 claude-sonnet-5", start.Message.Model)
	}
	if start.Message.Usage.InputTokens <= 0 {
		t.Fatalf("input_tokens = %d，期望正数", start.Message.Usage.InputTokens)
	}

	var blockStart struct {
		Index        int `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
		} `json:"content_block"`
	}
	decodeEvent(t, events[1], &blockStart)
	if blockStart.Index != 0 || blockStart.ContentBlock.Type != "text" {
		t.Fatalf("content_block_start 异常: %+v", blockStart)
	}

	var stop struct {
		Index int `json:"index"`
	}
	decodeEvent(t, events[3], &stop)
	if stop.Index != 0 {
		t.Fatalf("content_block_stop index = %d，期望 0", stop.Index)
	}

	if text := anthropicText(t, events); text != "你好，世界" {
		t.Fatalf("文本 = %q，期望 %q", text, "你好，世界")
	}
	if reason := anthropicStopReason(t, events); reason != "end_turn" {
		t.Fatalf("stop_reason = %q，期望 end_turn", reason)
	}
}

func TestAnthropicToolTurn(t *testing.T) {
	input := `{"path":"/tmp/a.txt","lines":10}`
	srv := startServer(t, Script{Turns: []Turn{{
		Tool: &ToolCall{ID: "toolu_test_1", Name: "read_file", Input: json.RawMessage(input)},
	}}})
	resp := postJSON(t, srv.URL()+"/v1/messages",
		`{"model":"claude-sonnet-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"read"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}

	events := parseSSE(t, resp.Body)
	want := []string{
		"message_start",
		"content_block_start",
		"content_block_delta",
		"content_block_stop",
		"message_delta",
		"message_stop",
	}
	if got := eventTypes(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件顺序 = %v，期望 %v", got, want)
	}

	var blockStart struct {
		Index        int `json:"index"`
		ContentBlock struct {
			Type  string         `json:"type"`
			ID    string         `json:"id"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content_block"`
	}
	decodeEvent(t, events[1], &blockStart)
	block := blockStart.ContentBlock
	if blockStart.Index != 0 || block.Type != "tool_use" {
		t.Fatalf("content_block_start 异常: %+v", blockStart)
	}
	if block.ID != "toolu_test_1" || block.Name != "read_file" {
		t.Fatalf("tool_use id/name = %q/%q", block.ID, block.Name)
	}
	if len(block.Input) != 0 {
		t.Fatalf("tool_use 起始 input 应为空对象，实际 %v", block.Input)
	}

	var delta struct {
		Index int `json:"index"`
		Delta struct {
			Type        string `json:"type"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	}
	decodeEvent(t, events[2], &delta)
	if delta.Index != 0 || delta.Delta.Type != "input_json_delta" {
		t.Fatalf("content_block_delta 异常: %+v", delta)
	}
	if delta.Delta.PartialJSON != input {
		t.Fatalf("partial_json = %q，期望 %q", delta.Delta.PartialJSON, input)
	}

	if reason := anthropicStopReason(t, events); reason != "tool_use" {
		t.Fatalf("stop_reason = %q，期望 tool_use", reason)
	}
}

func TestAnthropicTurnSwitchAfterToolResult(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{
		{Tool: &ToolCall{ID: "toolu_1", Name: "bash", Input: json.RawMessage(`{"command":"ls"}`)}},
		{Text: "命令执行完成"},
	}})

	first := postJSON(t, srv.URL()+"/v1/messages",
		`{"messages":[{"role":"user","content":"run ls"}]}`)
	firstEvents := parseSSE(t, first.Body)
	if reason := anthropicStopReason(t, firstEvents); reason != "tool_use" {
		t.Fatalf("第一轮 stop_reason = %q，期望 tool_use", reason)
	}

	// count_tokens 不应推进脚本回合，否则第二轮会回到 tool_use。
	ct := postJSON(t, srv.URL()+"/v1/messages/count_tokens",
		`{"messages":[{"role":"user","content":"run ls"}]}`)
	if ct.StatusCode != http.StatusOK {
		t.Fatalf("count_tokens 状态码 = %d，期望 200", ct.StatusCode)
	}
	var tokens struct {
		InputTokens int `json:"input_tokens"`
	}
	if err := json.NewDecoder(ct.Body).Decode(&tokens); err != nil {
		t.Fatalf("解析 count_tokens 响应失败: %v", err)
	}
	if tokens.InputTokens <= 0 {
		t.Fatalf("input_tokens = %d，期望正数", tokens.InputTokens)
	}

	second := postJSON(t, srv.URL()+"/v1/messages",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}]}`)
	secondEvents := parseSSE(t, second.Body)
	if text := anthropicText(t, secondEvents); text != "命令执行完成" {
		t.Fatalf("第二轮文本 = %q，期望 %q", text, "命令执行完成")
	}
	if reason := anthropicStopReason(t, secondEvents); reason != "end_turn" {
		t.Fatalf("第二轮 stop_reason = %q，期望 end_turn", reason)
	}
}

func TestOpenAIResponsesToolTurn(t *testing.T) {
	input := `{"city":"Paris"}`
	srv := startServer(t, Script{Turns: []Turn{{
		Tool: &ToolCall{ID: "call_test_1", Name: "get_weather", Input: json.RawMessage(input)},
	}}})
	resp := postJSON(t, srv.URL()+"/v1/responses",
		`{"model":"gpt-test","input":"weather?","stream":true,"tools":[{"type":"function","name":"get_weather","parameters":{}}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}

	events := parseSSE(t, resp.Body)
	want := []string{
		"response.created",
		"response.output_item.added",
		"response.function_call_arguments.delta",
		"response.function_call_arguments.done",
		"response.output_item.done",
		"response.completed",
	}
	if got := eventTypes(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件顺序 = %v，期望 %v", got, want)
	}

	// sequence_number 应严格递增。
	last := -1
	for _, ev := range events {
		var seq struct {
			SequenceNumber int `json:"sequence_number"`
		}
		decodeEvent(t, ev, &seq)
		if seq.SequenceNumber <= last {
			t.Fatalf("sequence_number 未递增: %d 在 %d 之后", seq.SequenceNumber, last)
		}
		last = seq.SequenceNumber
	}

	var added struct {
		OutputIndex int `json:"output_index"`
		Item        struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			CallID    string `json:"call_id"`
			Arguments string `json:"arguments"`
		} `json:"item"`
	}
	decodeEvent(t, events[1], &added)
	if added.OutputIndex != 0 || added.Item.Type != "function_call" {
		t.Fatalf("output_item.added 异常: %+v", added)
	}
	if added.Item.Name != "get_weather" || added.Item.CallID != "call_test_1" {
		t.Fatalf("function_call name/call_id = %q/%q", added.Item.Name, added.Item.CallID)
	}
	if added.Item.Arguments != "" {
		t.Fatalf("added 时 arguments 应为空，实际 %q", added.Item.Arguments)
	}

	var delta struct {
		ItemID string `json:"item_id"`
		Delta  string `json:"delta"`
	}
	decodeEvent(t, events[2], &delta)
	if delta.ItemID == "" || delta.Delta != input {
		t.Fatalf("arguments.delta 异常: %+v", delta)
	}

	var argsDone struct {
		ItemID    string `json:"item_id"`
		Arguments string `json:"arguments"`
	}
	decodeEvent(t, events[3], &argsDone)
	if argsDone.ItemID != delta.ItemID || argsDone.Arguments != input {
		t.Fatalf("arguments.done 异常: %+v", argsDone)
	}

	var itemDone struct {
		Item struct {
			Type      string `json:"type"`
			Status    string `json:"status"`
			Name      string `json:"name"`
			CallID    string `json:"call_id"`
			Arguments string `json:"arguments"`
		} `json:"item"`
	}
	decodeEvent(t, events[4], &itemDone)
	if itemDone.Item.Type != "function_call" || itemDone.Item.Status != "completed" || itemDone.Item.Arguments != input {
		t.Fatalf("output_item.done 异常: %+v", itemDone.Item)
	}

	var completed struct {
		Response struct {
			ID     string `json:"id"`
			Object string `json:"object"`
			Status string `json:"status"`
			Output []struct {
				Type      string `json:"type"`
				Name      string `json:"name"`
				CallID    string `json:"call_id"`
				Arguments string `json:"arguments"`
			} `json:"output"`
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		} `json:"response"`
	}
	decodeEvent(t, events[5], &completed)
	r := completed.Response
	if r.ID == "" || r.Object != "response" || r.Status != "completed" {
		t.Fatalf("response.completed 字段异常: %+v", r)
	}
	if len(r.Output) != 1 || r.Output[0].Type != "function_call" || r.Output[0].Arguments != input {
		t.Fatalf("response.completed output 异常: %+v", r.Output)
	}
	if r.Usage.TotalTokens != r.Usage.InputTokens+r.Usage.OutputTokens {
		t.Fatalf("usage total 不一致: %+v", r.Usage)
	}
}

func TestOpenAIResponsesTextTurn(t *testing.T) {
	srv := startServer(t, Script{
		Model: "gpt-5-fake",
		Turns: []Turn{{Text: "Hello from fake"}},
	})
	resp := postJSON(t, srv.URL()+"/v1/responses", `{"model":"gpt-test","input":"say hello"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}

	events := parseSSE(t, resp.Body)
	want := []string{
		"response.created",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.completed",
	}
	if got := eventTypes(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件顺序 = %v，期望 %v", got, want)
	}

	var added struct {
		Item struct {
			Type string `json:"type"`
		} `json:"item"`
	}
	decodeEvent(t, events[1], &added)
	if added.Item.Type != "message" {
		t.Fatalf("output_item.added item.type = %q，期望 message", added.Item.Type)
	}

	var textDelta struct {
		Delta string `json:"delta"`
	}
	decodeEvent(t, events[3], &textDelta)
	if textDelta.Delta != "Hello from fake" {
		t.Fatalf("output_text.delta = %q", textDelta.Delta)
	}

	var itemDone struct {
		Item struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	decodeEvent(t, events[6], &itemDone)
	if itemDone.Item.Type != "message" || len(itemDone.Item.Content) != 1 {
		t.Fatalf("output_item.done 异常: %+v", itemDone.Item)
	}
	if itemDone.Item.Content[0].Type != "output_text" || itemDone.Item.Content[0].Text != "Hello from fake" {
		t.Fatalf("output_item.done content 异常: %+v", itemDone.Item.Content[0])
	}

	var completed struct {
		Response struct {
			Model  string `json:"model"`
			Output []struct {
				Type string `json:"type"`
			} `json:"output"`
		} `json:"response"`
	}
	decodeEvent(t, events[7], &completed)
	if completed.Response.Model != "gpt-5-fake" {
		t.Fatalf("model = %q，期望 gpt-5-fake", completed.Response.Model)
	}
	if len(completed.Response.Output) != 1 || completed.Response.Output[0].Type != "message" {
		t.Fatalf("response.completed output 异常: %+v", completed.Response.Output)
	}
}

func TestOpenAIChatCompletionsNonStream(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{Text: "pong"}}})
	resp := postJSON(t, srv.URL()+"/v1/chat/completions",
		`{"model":"gpt-test","messages":[{"role":"user","content":"ping"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q，期望 application/json", ct)
	}

	var completion struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Role     string  `json:"role"`
				Content  *string `json:"content"`
				ToolCall []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&completion); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if completion.Object != "chat.completion" || completion.ID == "" {
		t.Fatalf("响应字段异常: %+v", completion)
	}
	if len(completion.Choices) != 1 {
		t.Fatalf("choices 数量 = %d，期望 1", len(completion.Choices))
	}
	choice := completion.Choices[0]
	if choice.Message.Role != "assistant" || choice.Message.Content == nil || *choice.Message.Content != "pong" {
		t.Fatalf("message 异常: %+v", choice.Message)
	}
	if choice.FinishReason != "stop" {
		t.Fatalf("finish_reason = %q，期望 stop", choice.FinishReason)
	}
	if len(choice.Message.ToolCall) != 0 {
		t.Fatalf("文本回合不应包含 tool_calls: %+v", choice.Message.ToolCall)
	}
}

func TestOpenAIChatCompletionsToolCalls(t *testing.T) {
	input := `{"path":"/tmp/b.txt"}`
	srv := startServer(t, Script{Turns: []Turn{{
		Tool: &ToolCall{ID: "call_chat_1", Name: "read_file", Input: json.RawMessage(input)},
	}}})
	resp := postJSON(t, srv.URL()+"/v1/chat/completions",
		`{"model":"gpt-test","messages":[{"role":"user","content":"read"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}

	var completion struct {
		Choices []struct {
			Message struct {
				Content  *string `json:"content"`
				ToolCall []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&completion); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	choice := completion.Choices[0]
	if choice.FinishReason != "tool_calls" {
		t.Fatalf("finish_reason = %q，期望 tool_calls", choice.FinishReason)
	}
	if len(choice.Message.ToolCall) != 1 {
		t.Fatalf("tool_calls 数量 = %d，期望 1", len(choice.Message.ToolCall))
	}
	call := choice.Message.ToolCall[0]
	if call.ID != "call_chat_1" || call.Type != "function" {
		t.Fatalf("tool_call 字段异常: %+v", call)
	}
	if call.Function.Name != "read_file" || call.Function.Arguments != input {
		t.Fatalf("function 字段异常: %+v", call.Function)
	}
	if choice.Message.Content != nil {
		t.Fatalf("纯工具回合 content 应为 null，实际 %q", *choice.Message.Content)
	}
}

func TestOpenAIChatCompletionsStream(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{Text: "streamed"}}})
	resp := postJSON(t, srv.URL()+"/v1/chat/completions",
		`{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"ping"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
	}

	events := parseSSE(t, resp.Body)
	if len(events) == 0 {
		t.Fatal("没有收到 SSE 事件")
	}
	if last := events[len(events)-1]; last.Data != "[DONE]" {
		t.Fatalf("最后一条 data = %q，期望 [DONE]", last.Data)
	}

	var text strings.Builder
	finishReason := ""
	chunks := 0
	for _, ev := range events {
		if ev.Data == "[DONE]" {
			continue
		}
		var chunk struct {
			Object  string `json:"object"`
			Choices []struct {
				Delta struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		decodeEvent(t, ev, &chunk)
		if chunk.Object != "chat.completion.chunk" {
			t.Fatalf("object = %q，期望 chat.completion.chunk", chunk.Object)
		}
		chunks++
		for _, choice := range chunk.Choices {
			text.WriteString(choice.Delta.Content)
			if choice.FinishReason != nil {
				finishReason = *choice.FinishReason
			}
		}
	}
	if chunks == 0 {
		t.Fatal("没有 chat.completion.chunk")
	}
	if text.String() != "streamed" {
		t.Fatalf("流式文本 = %q，期望 streamed", text.String())
	}
	if finishReason != "stop" {
		t.Fatalf("finish_reason = %q，期望 stop", finishReason)
	}
}

func TestProtocolCountersIndependent(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{
		{Text: "turn-0"},
		{Text: "turn-1"},
	}})

	for _, want := range []string{"turn-0", "turn-1"} {
		resp := postJSON(t, srv.URL()+"/v1/messages", `{"messages":[]}`)
		if text := anthropicText(t, parseSSE(t, resp.Body)); text != want {
			t.Fatalf("Anthropic 文本 = %q，期望 %q", text, want)
		}
	}

	// OpenAI 计数器独立，第一次 OpenAI 请求仍从 turn 0 开始。
	resp := postJSON(t, srv.URL()+"/v1/chat/completions",
		`{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&completion); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if got := completion.Choices[0].Message.Content; got != "turn-0" {
		t.Fatalf("OpenAI 首个回合 = %q，期望 turn-0", got)
	}
}

func TestRequestsRecorded(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{Text: "ok"}}})

	firstBody := `{"messages":[]}`
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/v1/messages", strings.NewReader(firstBody))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test", "fakellm")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发送请求失败: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	secondBody := `{"messages":[]}`
	ct := postJSON(t, srv.URL()+"/v1/messages/count_tokens", secondBody)
	_, _ = io.Copy(io.Discard, ct.Body)

	got := srv.Requests()
	if len(got) != 2 {
		t.Fatalf("记录请求数 = %d，期望 2", len(got))
	}
	if got[0].Path != "/v1/messages" {
		t.Fatalf("第 1 条 path = %q", got[0].Path)
	}
	if string(got[0].Body) != firstBody {
		t.Fatalf("第 1 条 body = %q，期望 %q", got[0].Body, firstBody)
	}
	if got[0].Header.Get("X-Test") != "fakellm" {
		t.Fatalf("第 1 条 Header 未记录 X-Test: %v", got[0].Header)
	}
	if got[0].At.IsZero() {
		t.Fatal("第 1 条 At 为零值")
	}
	if got[1].Path != "/v1/messages/count_tokens" || string(got[1].Body) != secondBody {
		t.Fatalf("第 2 条记录异常: %+v", got[1])
	}

	// 快照必须独立，修改返回值不能影响内部记录。
	got[0].Body[0] = 'X'
	if again := srv.Requests(); again[0].Body[0] == 'X' {
		t.Fatal("Requests 返回的 Body 不是独立副本")
	}
}

func TestUnknownPathReturns404(t *testing.T) {
	srv := startServer(t, Script{})
	resp := postJSON(t, srv.URL()+"/v1/unknown", `{}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("状态码 = %d，期望 404", resp.StatusCode)
	}
	if n := len(srv.Requests()); n != 1 {
		t.Fatalf("记录请求数 = %d，期望 1", n)
	}
}

func TestScriptedErrorTurn(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{StatusCode: http.StatusTooManyRequests}}})

	anthropicResp := postJSON(t, srv.URL()+"/v1/messages", `{"messages":[]}`)
	if anthropicResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("Anthropic 状态码 = %d，期望 429", anthropicResp.StatusCode)
	}
	var anthropicErr struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(anthropicResp.Body).Decode(&anthropicErr); err != nil {
		t.Fatalf("解析 Anthropic 错误失败: %v", err)
	}
	if anthropicErr.Type != "error" || anthropicErr.Error.Type != "rate_limit_error" {
		t.Fatalf("Anthropic 错误体异常: %+v", anthropicErr)
	}

	openAIResp := postJSON(t, srv.URL()+"/v1/chat/completions", `{"messages":[]}`)
	if openAIResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("OpenAI 状态码 = %d，期望 429", openAIResp.StatusCode)
	}
	var openAIErr struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(openAIResp.Body).Decode(&openAIErr); err != nil {
		t.Fatalf("解析 OpenAI 错误失败: %v", err)
	}
	if openAIErr.Error.Type != "invalid_request_error" {
		t.Fatalf("OpenAI 错误类型 = %q", openAIErr.Error.Type)
	}
}

func TestConcurrentRequests(t *testing.T) {
	srv := startServer(t, Script{Turns: []Turn{{Text: "x"}}})

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(srv.URL()+"/v1/messages", "application/json", strings.NewReader(`{"messages":[]}`))
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}()
	}
	wg.Wait()

	if got := len(srv.Requests()); got != n {
		t.Fatalf("记录请求数 = %d，期望 %d", got, n)
	}
}

// SelectTurn 按请求内容选回合：客户端插入辅助请求时，脚本不能因序号漂移
// 反复返回工具回合（子代理场景会因此无限派生）。
func TestSelectTurnUsesRequestShape(t *testing.T) {
	srv := startServer(t, Script{SelectTurn: func(request []byte, seq int) (Turn, bool) {
		if bytes.Contains(request, []byte("spawn-subagent")) {
			return Turn{Tool: &ToolCall{ID: "toolu_shape", Name: "Bash", Input: json.RawMessage(`{"command":"true"}`)}}, true
		}
		return Turn{Text: "done"}, true
	}})
	call := func(marker string) string {
		t.Helper()
		resp := postJSON(t, srv.URL()+"/v1/messages",
			`{"model":"claude-sonnet-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"`+marker+`"}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("状态码 = %d，期望 200", resp.StatusCode)
		}
		return anthropicStopReason(t, parseSSE(t, resp.Body))
	}
	if got := call("spawn-subagent"); got != "tool_use" {
		t.Fatalf("首次请求 stop_reason = %q，期望 tool_use", got)
	}
	if got := call("continue"); got != "end_turn" {
		t.Fatalf("后续文本请求 stop_reason = %q，期望 end_turn", got)
	}
	// seq 已推进到 2；Turns 轮转此时会返回文本，SelectTurn 必须仍按内容选工具回合。
	if got := call("spawn-subagent again"); got != "tool_use" {
		t.Fatalf("再次工具请求 stop_reason = %q，期望 tool_use", got)
	}
}
