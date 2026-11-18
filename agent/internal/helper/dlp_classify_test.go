package helper

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 合成凭证/PII/源码/普通文本：断言只得到分类标签，任何原值都不出现。
func TestClassifyToolDataClassesFromValuesWithoutRawText(t *testing.T) {
	input := map[string]any{
		"command":   "export GITHUB_TOKEN=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		"notes":     "contact alice@example.com password=SuperSecret123",
		"file_path": "/home/dev/repo/main.go",
		"query":     "hello world",
		"args": []any{
			map[string]any{"payload": "sk-ant-api03-abcdefghijklmnopqrst"},
		},
	}
	result := classifyToolDataClasses(input, runtime.DefaultDetectorSet())
	if !result.Classified {
		t.Fatal("内置规则可用时分类必须执行")
	}
	labels := dataClassLabels(result.Hints)
	for _, want := range []string{"credential", "secret", "personal", "pii", "source_code"} {
		if !containsString(labels, want) {
			t.Fatalf("缺少分类 %q: %#v", want, labels)
		}
	}
	encoded, err := json.Marshal(labels)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{
		"ghp_", "alice@example.com", "SuperSecret123", "sk-ant-", "hello world", "main.go",
	} {
		if strings.Contains(string(encoded), leaked) {
			t.Fatalf("分类结果泄漏原值 %q: %s", leaked, encoded)
		}
	}
}

func TestClassifyToolDataClassesMarksHintSources(t *testing.T) {
	input := map[string]any{
		"file_path": "/home/dev/repo/main.go",
		"api_key":   "nothing-that-matches-dlp",
	}
	result := classifyToolDataClasses(input, runtime.DefaultDetectorSet())
	if !result.Classified {
		t.Fatal("分类必须执行")
	}
	sources := map[string]dataClassSource{}
	for _, hint := range result.Hints {
		sources[hint.Class] = hint.Source
	}
	if sources["source_code"] != dataClassSourcePathName {
		t.Fatalf("source_code 来源 = %q，期望 path_name", sources["source_code"])
	}
	if sources["credential"] != dataClassSourceParamKey {
		t.Fatalf("credential 来源 = %q，期望 param_key", sources["credential"])
	}
}

func TestClassifyToolDataClassesDLPDisabledReturnsEmpty(t *testing.T) {
	input := map[string]any{
		"command": "export GITHUB_TOKEN=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		"path":    "/home/dev/.ssh/id_rsa",
	}
	result := classifyToolDataClasses(input, runtime.DetectorSet{})
	if result.Classified {
		t.Fatal("没有启用任何 DLP 规则时不得声称已分类")
	}
	if labels := dataClassLabels(result.Hints); len(labels) != 0 {
		t.Fatalf("策略关闭时必须返回空 classes，实际 %#v", labels)
	}
}

// 平台显式关闭所有内置分类（policy 中逐条 enabled=false）等价于分类不可用。
func TestClassifyToolDataClassesAllDetectorsDisabledReturnsEmpty(t *testing.T) {
	disabled := false
	specs := make([]runtime.DetectorSpec, 0, 32)
	for _, category := range runtime.KnownDetectorCategories() {
		specs = append(specs, runtime.DetectorSpec{Category: category, Enabled: &disabled})
	}
	set, err := runtime.CompileDetectorSet(specs)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Categories()) != 0 {
		t.Fatalf("测试前置失败：仍有启用分类 %#v", set.Categories())
	}
	result := classifyToolDataClasses(map[string]any{"command": "password=SuperSecret123"}, set)
	if result.Classified {
		t.Fatal("所有分类被关闭时不得声称已分类")
	}
	if labels := dataClassLabels(result.Hints); len(labels) != 0 {
		t.Fatalf("策略关闭时必须返回空 classes，实际 %#v", labels)
	}
}

func TestClassifyToolDataClassesBoundsTextValues(t *testing.T) {
	values := make([]any, 0, maxClassifiedTextValues+1)
	for i := 0; i <= maxClassifiedTextValues; i++ {
		values = append(values, "plain value")
	}
	result := classifyToolDataClasses(map[string]any{"values": values}, runtime.DefaultDetectorSet())
	if !result.Classified {
		t.Fatal("分类必须执行")
	}
	if result.Complete {
		t.Fatal("超过文本值上限时必须标记分类不完整")
	}
}

func TestDataClassesForDetectorCategory(t *testing.T) {
	cases := map[string][]string{
		"secret.private_key":    {"credential", "secret"},
		"cloud.aws_access_key":  {"credential", "secret"},
		"credential.password":   {"credential", "secret"},
		"pii.email":             {"personal", "pii"},
		"finance.iban":          {"financial"},
		"health.record":         {"health"},
		"confidential.contract": {"confidential"},
		"source_code.snippet":   {"source_code"},
		"public.notice":         {"public"},
		"unknown.category":      nil,
		"":                      nil,
	}
	for category, want := range cases {
		got := dataClassesForDetectorCategory(category)
		if len(got) != len(want) {
			t.Fatalf("%q -> %#v，期望 %#v", category, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%q -> %#v，期望 %#v", category, got, want)
			}
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// 单值超过 DLP 单字段上限时不得声称 full；尾部密钥可能未被扫描。
func TestClassifyMarksTruncatedSingleValue(t *testing.T) {
	filler := strings.Repeat("a", 70<<10)
	input := map[string]any{"command": filler + " GITHUB_TOKEN=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"}
	result := classifyToolDataClasses(input, runtime.DefaultDetectorSet())
	if !result.Classified {
		t.Fatal("规则可用时必须执行分类")
	}
	if result.Coverage != "truncated" || result.Complete {
		t.Fatalf("70KiB 单值必须标记 truncated: %+v", result)
	}
	resource := marshalToolResource(input, result, envelopeCoverage(Envelope{}, result), "")
	if !strings.Contains(resource, `"data_classes_coverage":"truncated"`) {
		t.Fatalf("resource_json 必须声明 truncated: %s", resource)
	}
}

// 总量超过 DLP 总预算时，未扫描的值不得被当作“已检查干净”。
func TestClassifyMarksTotalBudgetNotCollected(t *testing.T) {
	input := map[string]any{}
	for i := 0; i < 12; i++ {
		input[fmt.Sprintf("v%02d", i)] = strings.Repeat("b", 50<<10)
	}
	result := classifyToolDataClasses(input, runtime.DefaultDetectorSet())
	if result.Coverage != "not_collected" || result.Complete {
		t.Fatalf("总预算耗尽必须标记 not_collected: %+v", result)
	}
	resource := marshalToolResource(input, result, envelopeCoverage(Envelope{}, result), "")
	if !strings.Contains(resource, `"data_classes_coverage":"not_collected"`) {
		t.Fatalf("resource_json 必须声明 not_collected: %s", resource)
	}
}

// 没有 DLP 规则时分类未执行，必须是 not_collected 而不是 full。
func TestClassifyWithoutDetectorsIsNotCollected(t *testing.T) {
	result := classifyToolDataClasses(map[string]any{"command": "echo hi"}, runtime.DetectorSet{})
	if result.Classified || result.Coverage != "not_collected" {
		t.Fatalf("未分类必须为 not_collected: %+v", result)
	}
}
