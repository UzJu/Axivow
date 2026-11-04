package dlp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestDSHCapabilityParity 读取共享契约文件，确保 Backend 逐产品能力矩阵与
// Agent/契约不漂移。任一端新增或改名控制点都会让本测试失败。
func TestDSHCapabilityParity(t *testing.T) {
	path := filepath.Join("..", "..", "..", "api", "events", "deepseek-harness-capabilities.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取能力契约: %v", err)
	}
	var contract struct {
		Product   string `json:"product"`
		Canonical map[string]struct {
			Native      []string `json:"native"`
			Synchronous bool     `json:"synchronous"`
		} `json:"canonical"`
	}
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatalf("解析能力契约: %v", err)
	}
	if contract.Product != "deepseek-harness" {
		t.Fatalf("product = %q", contract.Product)
	}
	capabilities := productCanonicalCapabilities["deepseek-harness"]
	if len(capabilities) != len(contract.Canonical) {
		t.Fatalf("capability count = %d, contract = %d", len(capabilities), len(contract.Canonical))
	}
	for canonical, want := range contract.Canonical {
		got, ok := capabilities[canonical]
		if !ok {
			t.Fatalf("canonical %q missing from Backend matrix", canonical)
		}
		if !slices.Equal(got.Native, want.Native) {
			t.Fatalf("canonical %q native = %v, contract = %v", canonical, got.Native, want.Native)
		}
		if got.Synchronous != want.Synchronous {
			t.Fatalf("canonical %q synchronous = %v, contract = %v", canonical, got.Synchronous, want.Synchronous)
		}
		if !got.Verified || !got.FactsVisible {
			t.Fatalf("canonical %q must be a verified source mapping", canonical)
		}
	}
}
