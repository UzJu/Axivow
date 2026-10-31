package app

import "testing"

func TestMetadataStructNormalizesGoTypedValues(t *testing.T) {
	meta := map[string]any{
		"name":     "antd",
		"args":     []string{"npx", "-y", "@ant-design/mcp"},
		"env_keys": map[string]bool{"TOKEN": true, "EMPTY": false},
		"redacted": true,
	}
	st := metadataStruct(meta)
	if st == nil {
		t.Fatal("metadata struct should not be nil")
	}
	got := st.AsMap()
	if got["name"] != "antd" {
		t.Fatalf("name = %#v", got["name"])
	}
	args, ok := got["args"].([]any)
	if !ok || len(args) != 3 {
		t.Fatalf("args = %#v", got["args"])
	}
	env, ok := got["env_keys"].(map[string]any)
	if !ok || env["TOKEN"] != true {
		t.Fatalf("env_keys = %#v", got["env_keys"])
	}
}

func TestMetadataStructEmptyReturnsNil(t *testing.T) {
	if metadataStruct(nil) != nil {
		t.Fatal("nil metadata should stay nil")
	}
	if metadataStruct(map[string]any{}) != nil {
		t.Fatal("empty metadata should stay nil")
	}
}
