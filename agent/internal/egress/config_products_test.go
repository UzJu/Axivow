package egress

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestProductConfigAdmissionOpenClaw(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "openclaw.json")
	statePath := filepath.Join(dir, "state.json")
	original := `{
  "models": {"providers": {
    "blocked": {"baseUrl": "https://api.deepseek.com/v1", "api": "openai"},
    "good": {"baseUrl": "https://api.openai.com/v1", "api": "openai"}
  }},
  "keep": true
}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ProductConfigOptions{OpenClawPaths: []string{path}, StateFile: statePath}
	result, err := ApplyProductConfigAdmission(opts, []string{"api.deepseek.com"})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.State != StateApplied {
		t.Fatalf("state = %s", result.State)
	}
	var root map[string]any
	data, _ := os.ReadFile(path)
	_ = json.Unmarshal(data, &root)
	providers := objectAt(objectAt(root, "models"), "providers")
	if _, ok := providers["blocked"]; ok {
		t.Fatal("blocked provider still present")
	}
	if _, ok := providers["good"]; !ok {
		t.Fatal("allowed provider removed")
	}
	if root["keep"] != true {
		t.Fatal("unrelated key lost")
	}

	if _, err := RevertProductConfigAdmission(opts); err != nil {
		t.Fatalf("revert: %v", err)
	}
	data, _ = os.ReadFile(path)
	_ = json.Unmarshal(data, &root)
	providers = objectAt(objectAt(root, "models"), "providers")
	if _, ok := providers["blocked"]; !ok {
		t.Fatal("provider not restored")
	}
}

func TestProductConfigAdmissionCodex(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	statePath := filepath.Join(dir, "state.json")
	original := `model = "gpt-5"

[model_providers.blocked]
name = "blocked"
base_url = "https://api.deepseek.com/v1"

[model_providers.good]
name = "good"
base_url = "https://api.openai.com/v1"
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ProductConfigOptions{CodexPaths: []string{path}, StateFile: statePath}
	if _, err := ApplyProductConfigAdmission(opts, []string{"api.deepseek.com"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var root map[string]any
	data, _ := os.ReadFile(path)
	if err := toml.Unmarshal(data, &root); err != nil {
		t.Fatalf("edited TOML invalid: %v\n%s", err, data)
	}
	providers, _ := root["model_providers"].(map[string]any)
	if _, ok := providers["blocked"]; ok {
		t.Fatal("blocked provider still present")
	}
	if _, ok := providers["good"]; !ok {
		t.Fatal("allowed provider removed")
	}
	if _, err := RevertProductConfigAdmission(opts); err != nil {
		t.Fatalf("revert: %v", err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != original {
		t.Fatalf("codex config not restored:\n%s", data)
	}
}

func TestProductConfigAdmissionCline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "globalState.json")
	statePath := filepath.Join(dir, "state.json")
	original := `{"openAiBaseUrl":"https://api.deepseek.com/v1","apiProvider":"openai","keep":1}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ProductConfigOptions{ClinePaths: []string{path}, StateFile: statePath}
	if _, err := ApplyProductConfigAdmission(opts, []string{"api.deepseek.com"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var root map[string]any
	data, _ := os.ReadFile(path)
	_ = json.Unmarshal(data, &root)
	if _, ok := root["openAiBaseUrl"]; ok {
		t.Fatal("blocked base URL still present")
	}
	if root["keep"] != float64(1) {
		t.Fatal("unrelated key lost")
	}
	if _, err := RevertProductConfigAdmission(opts); err != nil {
		t.Fatalf("revert: %v", err)
	}
	data, _ = os.ReadFile(path)
	_ = json.Unmarshal(data, &root)
	if root["openAiBaseUrl"] != "https://api.deepseek.com/v1" {
		t.Fatal("base URL not restored")
	}
}

func TestProductConfigAdmissionSkipsMissingFiles(t *testing.T) {
	dir := t.TempDir()
	opts := ProductConfigOptions{
		OpenClawPaths: []string{filepath.Join(dir, "missing.json")},
		StateFile:     filepath.Join(dir, "state.json"),
	}
	result, err := ApplyProductConfigAdmission(opts, []string{"api.deepseek.com"})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.State != StateOff {
		t.Fatalf("state = %s", result.State)
	}
}

func TestRevertProductConfigKeepsStateOnFailure(t *testing.T) {
	dir := t.TempDir()
	// 把 Codex 恢复目标设成目录，writeFileAtomic 会失败。
	target := filepath.Join(dir, "codex-dir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "product-state.json")
	state := map[string]any{
		"codex": map[string][]byte{target: []byte("original")},
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := RevertProductConfigFromState(statePath)
	if err == nil {
		t.Fatal("恢复失败必须返回错误")
	}
	if result.State == StateReverted {
		t.Fatalf("失败不得报告 reverted: %+v", result)
	}
	if _, statErr := os.Stat(statePath); statErr != nil {
		t.Fatalf("恢复失败不得删除状态文件: %v", statErr)
	}
}
