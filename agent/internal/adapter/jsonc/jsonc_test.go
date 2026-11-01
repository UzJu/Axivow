package jsonc

import (
	"encoding/json"
	"strings"
	"testing"
)

func owned(b []byte) bool {
	return strings.Contains(string(b), "--managed-by axivow")
}

const managedGroup = `{"hooks":[{"type":"command","command":"/opt/axivow-agent hook --agent qoder --event PreToolUse --managed-by axivow","timeout":10,"async":false}]}`

func countGroups(t *testing.T, raw []byte, event string) int {
	t.Helper()
	hooks, err := ParseHooks(raw)
	if err != nil {
		t.Fatalf("ParseHooks: %v", err)
	}
	value, ok := hooks[event]
	if !ok {
		return 0
	}
	var groups []json.RawMessage
	if err := json.Unmarshal(value, &groups); err != nil {
		t.Fatalf("事件 %s 不是数组: %v", event, err)
	}
	return len(groups)
}

func TestUpsertPreservesCommentsAndUserEntries(t *testing.T) {
	sample := "{\n" +
		"  // 用户自己的配置\n" +
		"  \"model\": {\"name\": \"auto\"}, // 行尾注释\n" +
		"  \"hooks\": {\n" +
		"    // 用户 hook\n" +
		"    \"PreToolUse\": [\n" +
		"      {\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"user.sh\"}]}\n" +
		"    ],\n" +
		"    \"Stop\": []\n" +
		"  }\n" +
		"}\n"
	out, err := UpsertManagedGroup([]byte(sample), "PreToolUse", owned, []byte(managedGroup))
	if err != nil {
		t.Fatalf("UpsertManagedGroup: %v", err)
	}
	text := string(out)
	for _, want := range []string{"// 用户自己的配置", "// 行尾注释", "// 用户 hook", "user.sh", `"model"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("输出丢失 %q:\n%s", want, text)
		}
	}
	if got := countGroups(t, out, "PreToolUse"); got != 2 {
		t.Fatalf("PreToolUse 组数 = %d，期望 2\n%s", got, text)
	}
	if !json.Valid(StripComments(out)) {
		t.Fatalf("输出不是合法 JSON:\n%s", text)
	}
}

func TestUpsertIsIdempotent(t *testing.T) {
	first, err := UpsertManagedGroup([]byte("{}"), "PreToolUse", owned, []byte(managedGroup))
	if err != nil {
		t.Fatalf("首次写入: %v", err)
	}
	second, err := UpsertManagedGroup(first, "PreToolUse", owned, []byte(managedGroup))
	if err != nil {
		t.Fatalf("二次写入: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("重复写入不幂等:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
	if got := countGroups(t, second, "PreToolUse"); got != 1 {
		t.Fatalf("组数 = %d，期望 1", got)
	}
}

func TestUpsertReplacesManagedGroup(t *testing.T) {
	sample := "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      " + managedGroup + ",\n      {\"matcher\": \"Edit\", \"hooks\": [{\"type\": \"command\", \"command\": \"user.sh\"}]}\n    ]\n  }\n}\n"
	out, err := UpsertManagedGroup([]byte(sample), "PreToolUse", owned, []byte(strings.Replace(managedGroup, "10", "30", 1)))
	if err != nil {
		t.Fatalf("UpsertManagedGroup: %v", err)
	}
	if got := countGroups(t, out, "PreToolUse"); got != 2 {
		t.Fatalf("组数 = %d，期望 2（替换而非追加）", got)
	}
	if strings.Count(string(out), "--managed-by axivow") != 1 {
		t.Fatalf("自有组未去重:\n%s", out)
	}
	if !strings.Contains(string(out), "user.sh") {
		t.Fatalf("用户组丢失:\n%s", out)
	}
}

func TestRemoveManagedGroupsKeepsUserContent(t *testing.T) {
	sample := "{\n" +
		"  // 配置注释\n" +
		"  \"hooks\": {\n" +
		"    \"PreToolUse\": [\n" +
		"      " + managedGroup + ",\n" +
		"      {\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"user.sh\"}]}\n" +
		"    ],\n" +
		"    \"Stop\": [\n      " + managedGroup + "\n    ]\n" +
		"  }\n" +
		"}\n"
	out, err := RemoveManagedGroups([]byte(sample), owned)
	if err != nil {
		t.Fatalf("RemoveManagedGroups: %v", err)
	}
	if strings.Contains(string(out), "--managed-by axivow") {
		t.Fatalf("自有组未移除:\n%s", out)
	}
	if !strings.Contains(string(out), "// 配置注释") || !strings.Contains(string(out), "user.sh") {
		t.Fatalf("用户内容丢失:\n%s", out)
	}
	if got := countGroups(t, out, "PreToolUse"); got != 1 {
		t.Fatalf("PreToolUse 组数 = %d，期望 1", got)
	}
	if got := countGroups(t, out, "Stop"); got != 0 {
		t.Fatalf("空事件 Stop 应被删除，实际组数 = %d", got)
	}
	hooks, err := ParseHooks(out)
	if err != nil {
		t.Fatalf("ParseHooks: %v", err)
	}
	if _, ok := hooks["Stop"]; ok {
		t.Fatalf("Stop 事件键未被删除:\n%s", out)
	}
	if !json.Valid(StripComments(out)) {
		t.Fatalf("输出不是合法 JSON:\n%s", out)
	}
}

func TestUpsertIntoEmptyFile(t *testing.T) {
	out, err := UpsertManagedGroup(nil, "PreToolUse", owned, []byte(managedGroup))
	if err != nil {
		t.Fatalf("UpsertManagedGroup: %v", err)
	}
	if !json.Valid(StripComments(out)) {
		t.Fatalf("空文件写入结果不是合法 JSON:\n%s", out)
	}
	if got := countGroups(t, out, "PreToolUse"); got != 1 {
		t.Fatalf("组数 = %d，期望 1", got)
	}
}

func TestUpsertPreservesBOMAndCRLF(t *testing.T) {
	sample := "\xEF\xBB\xBF{\r\n  \"hooks\": {\r\n    \"Stop\": []\r\n  }\r\n}\r\n"
	out, err := UpsertManagedGroup([]byte(sample), "PreToolUse", owned, []byte(managedGroup))
	if err != nil {
		t.Fatalf("UpsertManagedGroup: %v", err)
	}
	if !strings.HasPrefix(string(out), "\xEF\xBB\xBF") {
		t.Fatalf("BOM 丢失")
	}
	if !strings.Contains(string(out), "\r\n") {
		t.Fatalf("CRLF 换行风格丢失:\n%q", out)
	}
	if !json.Valid(StripComments(out[3:])) {
		t.Fatalf("输出不是合法 JSON:\n%s", out)
	}
}

func TestStripCommentsKeepsURLs(t *testing.T) {
	sample := []byte(`{"url": "https://example.com//path", "note": "a /* b */ c"}`)
	out := StripComments(sample)
	if string(out) != string(sample) {
		t.Fatalf("字符串内的注释标记被误删: %s", out)
	}
}

func TestMalformedJSONReturnsError(t *testing.T) {
	if _, err := UpsertManagedGroup([]byte(`{"hooks": {`), "PreToolUse", owned, []byte(managedGroup)); err == nil {
		t.Fatal("损坏 JSON 应返回错误")
	}
	if _, err := RemoveManagedGroups([]byte(`{"hooks": [`), owned); err == nil {
		t.Fatal("损坏 JSON 应返回错误")
	}
}

func TestHooksMustBeObject(t *testing.T) {
	if _, err := UpsertManagedGroup([]byte(`{"hooks": []}`), "PreToolUse", owned, []byte(managedGroup)); err == nil {
		t.Fatal("hooks 非对象应返回错误")
	}
}
