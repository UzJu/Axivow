package workbuddy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestModelsJSONExtractsOnlyEndpointAndModel(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "models.json"), `{
  "models": [
    {"name": "demo-model", "base_url": "https://user:pass@llm.example.com/v1?key=query-secret#frag", "api_key": "api-key-secret"}
  ]
}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法 models.json 不应使快照不完整")
	}
	var endpoint inventory.Asset
	found := false
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetModelEndpoint && a.Metadata["model"] == "demo-model" && a.Metadata["endpoint"] != nil {
			endpoint = a
			found = true
		}
	}
	if !found {
		t.Fatalf("未发现模型端点资产: %+v", snap.Assets)
	}
	if endpoint.Metadata["endpoint"] != "https://llm.example.com/v1" {
		t.Fatalf("endpoint 未归一化: %+v", endpoint.Metadata["endpoint"])
	}
	if endpoint.Metadata["host"] != "llm.example.com" {
		t.Fatalf("host = %+v", endpoint.Metadata["host"])
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"query-secret", "api-key-secret", "user:pass"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("models.json 资产泄漏了 %q", secret)
		}
	}
}

func TestModelsJSONNestedProviders(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "models.json"), `{
  "providers": {
    "internal": {
      "baseURL": "https://internal.example.com/openai",
      "models": ["model-a", "model-b"]
    }
  }
}`)

	snap := Discover(context.Background(), testOptions(home))
	var models []string
	for _, a := range snap.Assets {
		if a.AssetType != inventory.AssetModelEndpoint {
			continue
		}
		if model, ok := a.Metadata["model"].(string); ok {
			models = append(models, model)
		}
		if a.Metadata["endpoint"] != nil && a.Metadata["endpoint"] != "https://internal.example.com/openai" {
			t.Fatalf("嵌套 provider endpoint = %+v", a.Metadata["endpoint"])
		}
	}
	if len(models) != 2 {
		t.Fatalf("嵌套 models 列表应产生 2 个条目，实际 %#v", models)
	}
}

func TestConfigYAMLRecordsKeysOnly(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "config.yaml"), `model: demo
api_key: yaml-secret-value
providers:
  internal:
    base_url: https://internal.example.com
`)

	snap := Discover(context.Background(), testOptions(home))
	var config inventory.Asset
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetModelEndpoint && a.SourceKey == "workbuddy:config:yaml" {
			config = a
		}
	}
	if config.SourceKey == "" {
		t.Fatalf("未发现 config.yaml 资产: %+v", snap.Assets)
	}
	keys, ok := config.Metadata["keys"].([]string)
	if !ok || len(keys) != 3 || keys[0] != "api_key" || keys[1] != "model" || keys[2] != "providers" {
		t.Fatalf("config.yaml keys = %#v", config.Metadata["keys"])
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "yaml-secret-value") {
		t.Fatal("config.yaml 的值不应进入资产")
	}
}

func TestModelsJSONDoesNotTreatSecretArraysAsModels(t *testing.T) {
	secretKeys := []string{
		"api_keys", "apiKey", "token", "secret", "password",
		"headers", "env", "authorization", "cookie",
	}
	for _, key := range secretKeys {
		t.Run(key, func(t *testing.T) {
			home := t.TempDir()
			body := fmt.Sprintf(`{"models":{%q:["sk-live-xxx"]}}`, key)
			writeFixture(t, filepath.Join(home, ".workbuddy", "models.json"), body)

			snap := Discover(context.Background(), testOptions(home))
			if !snap.Complete {
				t.Fatal("合法的 models.json 对象不应使快照不完整")
			}
			data, err := json.Marshal(snap)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "sk-live-xxx") {
				t.Fatalf("敏感键 %q 的字符串数组被当作模型名写入资产", key)
			}
			for _, a := range snap.Assets {
				if a.AssetType == inventory.AssetModelEndpoint {
					t.Fatalf("敏感键 %q 不应产生模型端点资产: %+v", key, a.Metadata)
				}
			}
		})
	}
}

func TestBrokenModelsJSONMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "models.json"), `{"models":`)
	snap := Discover(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("无法解析的 models.json 应使快照不完整")
	}
	broken := findAsset(t, snap, inventory.AssetModelEndpoint, "workbuddy:models")
	if broken.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("broken models permission_state = %s", broken.PermissionState)
	}
}

// TestSensitiveModelKeysUseEnvWordBoundary 验证 `env` 只匹配独立词，不误伤
// environment/envoy 这类普通键。
func TestSensitiveModelKeysUseEnvWordBoundary(t *testing.T) {
	for _, key := range []string{"env", "env_vars", "AWS_ENV", "env-var", "api_key", "apiKeys", "headers"} {
		if !isSensitiveModelKey(key) {
			t.Errorf("%q 应视为敏感键", key)
		}
	}
	for _, key := range []string{"environment", "envoy"} {
		if isSensitiveModelKey(key) {
			t.Errorf("%q 不应视为敏感键", key)
		}
	}
}

// TestModelsFromJSONKeepsEnvironmentContainer 验证 environment 容器下的模型
// 仍会被发现，不会被敏感键规则整段跳过。
func TestModelsFromJSONKeepsEnvironmentContainer(t *testing.T) {
	entries, err := modelsFromJSON([]byte(`{"providers":{"environment":{"models":["demo-model"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].name != "demo-model" {
		t.Fatalf("entries = %+v, want demo-model", entries)
	}
}
