package deepseekharness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestDSHCapabilityContractParity 读取共享契约文件，确认 Agent 事件目录与
// 同步控制点声明没有单边漂移。Backend 侧有对应测试读取同一文件。
func TestDSHCapabilityContractParity(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "api", "events", "deepseek-harness-capabilities.json")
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
		SynchronousOnly []string `json:"synchronous_only"`
	}
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatalf("解析能力契约: %v", err)
	}
	if contract.Product != productID {
		t.Fatalf("product = %q", contract.Product)
	}
	for canonical, entry := range contract.Canonical {
		for _, native := range entry.Native {
			if !slices.Contains(observeEvents, native) {
				t.Fatalf("canonical %q native %q missing from the adapter catalog", canonical, native)
			}
			if entry.Synchronous != slices.Contains(synchronousEvents, native) {
				t.Fatalf("canonical %q native %q synchronous mismatch", canonical, native)
			}
		}
	}
	// 反向：同步控制点必须出现在契约里，不能有未登记的同步点。
	for _, native := range synchronousEvents {
		found := slices.Contains(contract.SynchronousOnly, native)
		for _, entry := range contract.Canonical {
			if entry.Synchronous && slices.Contains(entry.Native, native) {
				found = true
			}
		}
		if !found {
			t.Fatalf("synchronous event %q is not declared in the shared contract", native)
		}
	}
}
