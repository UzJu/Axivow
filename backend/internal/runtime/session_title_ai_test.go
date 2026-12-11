package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildSessionTitleInputBoundsPrompt(t *testing.T) {
	raw := BuildSessionTitleInput("  请检查部署脚本  ", 3)
	var doc struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("标题输入应为有效 JSON: %v", err)
	}
	if doc.Prompt != "请检查" {
		t.Fatalf("prompt = %q，期望按 rune 截断且去除首尾空白", doc.Prompt)
	}
}

func TestParseSessionTitleOutputAcceptsJSON(t *testing.T) {
	title, err := ParseSessionTitleOutput(`{"title":"修复登录流程"}`, MaxSessionTitleRunes)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if title != "修复登录流程" {
		t.Fatalf("title = %q", title)
	}
}

func TestParseSessionTitleOutputStripsCodeFence(t *testing.T) {
	title, err := ParseSessionTitleOutput("```json\n{\"title\":\"排查部署失败\"}\n```", MaxSessionTitleRunes)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if title != "排查部署失败" {
		t.Fatalf("title = %q", title)
	}
}

func TestParseSessionTitleOutputNormalizes(t *testing.T) {
	title, err := ParseSessionTitleOutput(`{"title":"  \"多行\n标题\"  "}`, MaxSessionTitleRunes)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if title != "多行 标题" {
		t.Fatalf("title = %q，期望折叠空白并去掉引号", title)
	}
}

func TestParseSessionTitleOutputTruncatesOverlong(t *testing.T) {
	title, err := ParseSessionTitleOutput(`{"title":"`+strings.Repeat("长", 80)+`"}`, 10)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got := len([]rune(title)); got != 10 {
		t.Fatalf("标题长度 = %d，期望 10", got)
	}
	if !strings.HasSuffix(title, "…") {
		t.Fatalf("超长标题应带省略号: %q", title)
	}
}

func TestParseSessionTitleOutputRejectsInvalid(t *testing.T) {
	cases := []string{
		``,
		`not json`,
		`{"title":""}`,
		`{"title":"a"}`,
		`{"title":123}`,
	}
	for _, input := range cases {
		if _, err := ParseSessionTitleOutput(input, MaxSessionTitleRunes); err == nil {
			t.Fatalf("输入 %q 应被拒绝", input)
		}
	}
}

func TestParseSessionTitleOutputIgnoresUnknownFields(t *testing.T) {
	title, err := ParseSessionTitleOutput(`{"title":"修复登录","extra":"ignored"}`, MaxSessionTitleRunes)
	if err != nil {
		t.Fatalf("未知字段不应导致失败: %v", err)
	}
	if title != "修复登录" {
		t.Fatalf("title = %q", title)
	}
}
