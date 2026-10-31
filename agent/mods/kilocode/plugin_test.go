package modsasset

import (
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	"go.yaml.in/yaml/v3"
)

// kiloManifest 是 manifest.yaml 的 Go 视图；字段名与清单一致。
type kiloManifest struct {
	Product               string   `yaml:"product"`
	PluginID              string   `yaml:"plugin_id"`
	InstalledFile         string   `yaml:"installed_file"`
	Marker                string   `yaml:"marker"`
	MinimumProductVersion string   `yaml:"minimum_product_version"`
	Subscriptions         []string `yaml:"subscriptions"`
}

func loadKiloManifest(t *testing.T) kiloManifest {
	t.Helper()
	var manifest kiloManifest
	if err := yaml.Unmarshal([]byte(Manifest), &manifest); err != nil {
		t.Fatalf("解析 manifest.yaml: %v", err)
	}
	return manifest
}

func TestManifestMetadata(t *testing.T) {
	manifest := loadKiloManifest(t)
	if manifest.Product != "kilocode" {
		t.Fatalf("product = %q，期望 kilocode", manifest.Product)
	}
	if manifest.PluginID != "axivow-kilocode" {
		t.Fatalf("plugin_id = %q，期望 axivow-kilocode", manifest.PluginID)
	}
	// Kilo 扫描 {plugin,plugins}/*.{ts,js}；安装文件必须保持 .js，不能改成 .mjs。
	if manifest.InstalledFile != "axivow.js" {
		t.Fatalf("installed_file = %q，期望 axivow.js", manifest.InstalledFile)
	}
	if manifest.Marker != "managed-by: axivow" {
		t.Fatalf("marker = %q，期望 managed-by: axivow", manifest.Marker)
	}
	if manifest.MinimumProductVersion != "7.8.0" {
		t.Fatalf("minimum_product_version = %q，期望 7.8.0", manifest.MinimumProductVersion)
	}
}

// TestManifestSubscriptionsMatchRuntimeCatalog 是 manifest 与 Go 事件目录的唯一
// 一致性约束：订阅集合必须与 runtime.RegisteredEventsFor("kilocode") 完全相同。
func TestManifestSubscriptionsMatchRuntimeCatalog(t *testing.T) {
	manifest := loadKiloManifest(t)
	got := append([]string(nil), manifest.Subscriptions...)
	sort.Strings(got)

	want := runtime.RegisteredEventsFor("kilocode")
	if len(want) == 0 {
		t.Fatal("runtime 未注册 kilocode 事件目录")
	}
	if len(got) != len(want) {
		t.Fatalf("manifest 订阅数 = %d，runtime 目录 = %d\nmanifest: %v\nruntime: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("manifest 订阅与 runtime 目录不一致\nmanifest: %v\nruntime: %v", got, want)
		}
	}
}

func TestManifestSubscriptionsAreUnique(t *testing.T) {
	manifest := loadKiloManifest(t)
	seen := make(map[string]bool, len(manifest.Subscriptions))
	for _, name := range manifest.Subscriptions {
		if seen[name] {
			t.Fatalf("manifest 订阅重复: %s", name)
		}
		seen[name] = true
	}
}

// TestPluginTemplateConstants 断言安装器与插件之间的常量契约；安装器会把这些
// 占位符渲染为实际值。
func TestPluginTemplateConstants(t *testing.T) {
	firstLine := PluginJS
	if index := strings.IndexByte(firstLine, '\n'); index >= 0 {
		firstLine = firstLine[:index]
	}
	if !strings.Contains(firstLine, "managed-by: axivow") {
		t.Fatalf("plugin.js 首行缺少 marker，实际: %q", firstLine)
	}
	for _, want := range []string{
		"const STATE_PATH",
		"const EXE_PATH",
		"const CONFIG_PATH",
		"const PRODUCT_VERSION",
		"const HOOK_TIMEOUT_MS",
		"const FALLBACK_TIMEOUT_MS",
		"const OBSERVE_THROTTLE_MS",
		`"__AXIVOW_STATE_PATH__"`,
		`"__AXIVOW_EXE_PATH__"`,
		`"__AXIVOW_CONFIG_PATH__"`,
		"x-axivow-capability",
		"x-axivow-agent-product",
		`"/v1/hook"`,
		"axivow.kilocode.plugin/v1",
		"axivow.kilocode.decision/v1",
		`id: PLUGIN_ID`,
		"export default",
	} {
		if !strings.Contains(PluginJS, want) {
			t.Errorf("plugin.js 缺少 %q", want)
		}
	}
}

// TestPluginForwardsOnlyCatalogBusEvents 断言每个 event.* 订阅在插件的总线
// 白名单里都有对应原生事件名，避免 manifest 与插件路由漂移。
func TestPluginForwardsOnlyCatalogBusEvents(t *testing.T) {
	manifest := loadKiloManifest(t)
	for _, name := range manifest.Subscriptions {
		if !strings.HasPrefix(name, "event.") {
			continue
		}
		native := strings.TrimPrefix(name, "event.")
		if !strings.Contains(PluginJS, `"`+native+`"`) {
			t.Errorf("plugin.js 总线白名单缺少 %q（manifest 订阅 %s）", native, name)
		}
	}
}

// TestPluginHardeningGuards 断言评审要求的失败收敛点仍然存在：loopback 用
// URL 解析、CLI 子进程 stdin/stdout 监听 error、redact 失败计数、after 回退。
func TestPluginHardeningGuards(t *testing.T) {
	for _, want := range []string{
		"new URL(",
		`child.stdin.on("error"`,
		`child.stdout.on("error"`,
		"redact_skipped",
		"canRewriteArgs",
		"applyOutputRedaction",
	} {
		if !strings.Contains(PluginJS, want) {
			t.Errorf("plugin.js 缺少加固逻辑 %q", want)
		}
	}
	// before 与 after 都必须回退 CLI。
	if count := strings.Count(PluginJS, "fallbackCli(envelope, FALLBACK_TIMEOUT_MS)"); count < 2 {
		t.Errorf("plugin.js 的 before/after 都应回退 CLI，实际出现 %d 次", count)
	}
}

// TestPluginEnvelopeCapGuards 断言 240 KiB 上限、紧凑信封字段与唯一序列化
// 入口存在；同步、观察与 CLI 回退都经过 serializeEnvelope。
func TestPluginEnvelopeCapGuards(t *testing.T) {
	for _, want := range []string{
		"MAX_BODY_CHARS = 240 * 1024",
		"truncated_oversize",
		"payloadChars",
		"serializeEnvelope",
		"__axivowTestHooks",
		"compact.truncated = true",
	} {
		if !strings.Contains(PluginJS, want) {
			t.Errorf("plugin.js 缺少 envelope cap 逻辑 %q", want)
		}
	}
	// 定义 + helper 发送 + CLI 回退至少三处使用。
	if count := strings.Count(PluginJS, "serializeEnvelope("); count < 3 {
		t.Errorf("serializeEnvelope 应覆盖同步与 CLI 回退，实际出现 %d 次", count)
	}
}

// TestPluginImportsOnlyNodeBuiltins 防止插件引入 npm 依赖；纯 ESM 单文件是
// 安装与信任模型的前提。
func TestPluginImportsOnlyNodeBuiltins(t *testing.T) {
	for _, line := range strings.Split(PluginJS, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "import ") {
			continue
		}
		if !strings.Contains(trimmed, `from "node:`) {
			t.Errorf("plugin.js 只允许导入 node: 内置模块，实际: %s", trimmed)
		}
	}
	if strings.Contains(PluginJS, "require(") {
		t.Error("plugin.js 不得使用 require()")
	}
}
