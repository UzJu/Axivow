package protocol

import (
	"encoding/json"
	"fmt"
)

type Responses struct{}

func (Responses) Name() string { return "openai-responses" }

func (Responses) Match(host, path string) bool { return hasPath(path, "/v1/responses") }

// ExtractRequest 提取 Responses 请求中的全部用户可读文本。
//
// input 是联合类型：字符串，或 EasyInputMessage / function_call_output /
// function_call 等 item 数组。message.type 可省略，content 可以是字符串或
// part 数组。任何“合法但读不出正文”的形态都返回 ErrIncompleteInspection，
// 不能返回空结果冒充检查成功。
func (Responses) ExtractRequest(body []byte) ([]TextField, error) {
	var req struct {
		Instructions string          `json:"instructions"`
		Input        json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("解析 Responses 请求: %w", err)
	}
	var out []TextField
	if req.Instructions != "" {
		out = append(out, TextField{Path: "$.instructions", Value: req.Instructions})
	}
	if len(req.Input) == 0 || string(req.Input) == "null" {
		return out, nil
	}
	var s string
	if json.Unmarshal(req.Input, &s) == nil {
		if s != "" {
			out = append(out, TextField{Path: "$.input", Value: s})
		}
		return out, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(req.Input, &items); err != nil {
		// input 既不是字符串也不是数组：无法判断是否含正文。
		return out, ErrIncompleteInspection
	}
	incomplete := false
	for i, rawItem := range items {
		prefix := fmt.Sprintf("$.input[%d]", i)
		fields, ok := responsesItemFields(prefix, rawItem)
		if !ok {
			incomplete = true
		}
		out = append(out, fields...)
	}
	if incomplete {
		return out, ErrIncompleteInspection
	}
	return out, nil
}

// responsesItemKindsWithoutText 是确定不承载用户可读文本的 item 类型；
// 它们被跳过而不是判为不完整。
var responsesItemKindsWithoutText = map[string]bool{
	"item_reference":        true,
	"input_image":           true,
	"input_file":            true,
	"input_audio":           true,
	"computer_call_output":  true,
	"web_search_call":       true,
	"file_search_call":      true,
	"image_generation_call": true,
	"code_interpreter_call": true,
	"mcp_list_tools":        true,
	"mcp_approval_response": true,
}

// responsesItemFields 返回一个 item 内所有可读文本。第二个返回值为 false
// 表示存在无法检查的位置。
func responsesItemFields(prefix string, raw json.RawMessage) ([]TextField, bool) {
	var item map[string]json.RawMessage
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, false
	}
	itemType := jsonString(item["type"])
	if itemType == "" {
		// EasyInputMessage 的 type 可省略；没有 type 也没有 role/content 的
		// 对象无法判断语义。
		if _, hasRole := item["role"]; hasRole {
			itemType = "message"
		} else if _, hasContent := item["content"]; hasContent {
			itemType = "message"
		} else {
			return nil, false
		}
	}
	if responsesItemKindsWithoutText[itemType] {
		return nil, true
	}
	switch itemType {
	case "message":
		return responsesMessageFields(prefix+".content", item["content"])
	case "function_call_output":
		return responsesTextField(prefix+".output", item["output"])
	case "function_call":
		return responsesTextField(prefix+".arguments", item["arguments"])
	case "reasoning":
		// reasoning 的密文不可检查，但 summary[].text 是正文，必须提取。
		return responsesSummaryFields(prefix+".summary", item["summary"])
	case "custom_tool_call":
		return responsesTextField(prefix+".input", item["input"])
	case "custom_tool_call_output":
		return responsesTextField(prefix+".output", item["output"])
	default:
		// 未知 item 类型可能携带正文：不猜，报不完整。
		return nil, false
	}
}

// responsesMessageFields 处理 content 的字符串形式与 part 数组形式。
func responsesMessageFields(prefix string, raw json.RawMessage) ([]TextField, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	if text := jsonString(raw); text != "" {
		return []TextField{{Path: prefix, Value: text}}, true
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, false
	}
	out := make([]TextField, 0, len(parts))
	complete := true
	for i, rawPart := range parts {
		path := fmt.Sprintf("%s[%d]", prefix, i)
		part, ok := responsesPartFields(path, rawPart)
		if !ok {
			complete = false
		}
		out = append(out, part...)
	}
	return out, complete
}

// responsesPartTextTypes 是带正文的 content part 类型；未知类型按不完整处理。
var responsesPartTextTypes = map[string]bool{
	"input_text":   true,
	"output_text":  true,
	"text":         true,
	"refusal":      true,
	"summary_text": true,
}

func responsesPartFields(prefix string, raw json.RawMessage) ([]TextField, bool) {
	var part map[string]json.RawMessage
	if err := json.Unmarshal(raw, &part); err != nil {
		// part 也可能是裸字符串（上游容错），按正文处理。
		if text := jsonString(raw); text != "" {
			return []TextField{{Path: prefix, Value: text}}, true
		}
		return nil, false
	}
	partType := jsonString(part["type"])
	if partType == "" {
		// 没有 type 时按字段名判断。
		if text := jsonString(part["text"]); text != "" {
			return []TextField{{Path: prefix + ".text", Value: text}}, true
		}
		return nil, false
	}
	if !responsesPartTextTypes[partType] {
		if responsesItemKindsWithoutText[partType] {
			return nil, true
		}
		return nil, false
	}
	if text := jsonString(part["text"]); text != "" {
		return []TextField{{Path: prefix + ".text", Value: text}}, true
	}
	if text := jsonString(part["refusal"]); text != "" {
		return []TextField{{Path: prefix + ".refusal", Value: text}}, true
	}
	return nil, true
}

// responsesSummaryFields 提取 reasoning.summary[].text；摘要缺失不算不完整
// （密文推理没有可读正文）。
func responsesSummaryFields(prefix string, raw json.RawMessage) ([]TextField, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, false
	}
	out := make([]TextField, 0, len(parts))
	for i, part := range parts {
		if text := jsonString(part["text"]); text != "" {
			out = append(out, TextField{Path: fmt.Sprintf("%s[%d].text", prefix, i), Value: text})
		}
	}
	return out, true
}

func responsesTextField(path string, raw json.RawMessage) ([]TextField, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	text := jsonString(raw)
	if text == "" {
		// 非字符串形态（对象/数组）无法检查。
		return nil, false
	}
	return []TextField{{Path: path, Value: text}}, true
}

// jsonString 返回字符串值；非字符串或空返回 ""。
func jsonString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
