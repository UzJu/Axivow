package openclaw

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseJSON5ConfigFeatures(t *testing.T) {
	raw := []byte("\xEF\xBB\xBF{\n" +
		"  // line comment\n" +
		"  plugins: {\n" +
		"    enabled: true,\n" +
		"    allow: ['other', \"axivow-security\",],\n" +
		"    'hyphen-key': { nested: { value: +0x10 }, },\n" +
		"    /* block comment */ load: { paths: ['/a\\\\b', 'line\\nnext'] },\n" +
		"  },\n" +
		"}\n")
	root, err := parseJSON5(raw)
	if err != nil {
		t.Fatalf("parseJSON5: %v", err)
	}
	obj, ok := root.(map[string]any)
	if !ok {
		t.Fatalf("root = %T", root)
	}
	plugins := obj["plugins"].(map[string]any)
	if plugins["enabled"] != true {
		t.Fatalf("enabled = %v", plugins["enabled"])
	}
	allow := plugins["allow"].([]any)
	if len(allow) != 2 || allow[0] != "other" || allow[1] != AxivowPluginID {
		t.Fatalf("allow = %v", allow)
	}
	hyphen := plugins["hyphen-key"].(map[string]any)["nested"].(map[string]any)
	if hyphen["value"] != float64(16) {
		t.Fatalf("hex value = %v", hyphen["value"])
	}
	paths := plugins["load"].(map[string]any)["paths"].([]any)
	if len(paths) != 2 || paths[0] != `/a\b` || paths[1] != "line\nnext" {
		t.Fatalf("paths = %q", paths)
	}
}

func TestParseJSON5RejectsUnsupportedSyntax(t *testing.T) {
	for _, raw := range []string{
		`{plugins: {allow: [unquotedValue]}}`,
		`{plugins: {`,
		`{plugins: {allow: ['unterminated]}}`,
		`{plugins: {allow: ['x']} trailing`,
	} {
		if _, err := parseJSON5([]byte(raw)); err == nil {
			t.Fatalf("parseJSON5(%q) 应返回错误", raw)
		}
	}
}

func TestConfigGetReadsJSON5WithoutCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "openclaw.json")
	content := `{
  // OpenClaw 用户配置通常带注释和尾随逗号
  plugins: {
    enabled: true,
    allow: ['other', 'axivow-security',],
    load: { paths: ['/p'] },
    entries: {
      'axivow-security': { enabled: true, hooks: { allowConversationAccess: true } },
    },
  },
}
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	old := runOpenClawCLI
	runOpenClawCLI = func(context.Context, string, string, string, ...string) ([]byte, error) {
		t.Fatal("可解析的 JSON5 配置不得调用 CLI")
		return nil, nil
	}
	t.Cleanup(func() { runOpenClawCLI = old })

	allow, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.allow")
	if err != nil || strings.Join(allow, ",") != "other,"+AxivowPluginID {
		t.Fatalf("allow = %v, err = %v", allow, err)
	}
	paths, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.load.paths")
	if err != nil || strings.Join(paths, ",") != "/p" {
		t.Fatalf("paths = %v, err = %v", paths, err)
	}
	plugins, err := configGetObject(context.Background(), "openclaw", dir, path, "plugins")
	if err != nil || plugins == nil || plugins["enabled"] != true {
		t.Fatalf("plugins = %v, err = %v", plugins, err)
	}
	entry, ok := plugins["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
	if !ok || entry["enabled"] != true {
		t.Fatalf("entry = %v", plugins["entries"])
	}
	missing, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.deny")
	if err != nil || missing != nil {
		t.Fatalf("missing path = %v, err = %v", missing, err)
	}
}

func TestConfigGetFallsBackToCLIForUnsupportedJSON5(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "openclaw.json")
	if err := os.WriteFile(path, []byte(`{plugins: {allow: [unquotedToken]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := runOpenClawCLI
	called := 0
	runOpenClawCLI = func(context.Context, string, string, string, ...string) ([]byte, error) {
		called++
		return []byte(`["axivow-security"]`), nil
	}
	t.Cleanup(func() { runOpenClawCLI = old })

	allow, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.allow")
	if err != nil || strings.Join(allow, ",") != AxivowPluginID {
		t.Fatalf("allow = %v, err = %v", allow, err)
	}
	if called != 1 {
		t.Fatalf("CLI calls = %d, want 1", called)
	}
}
