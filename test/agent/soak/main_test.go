package main

import "testing"

func TestBuildArgsInjectsDefaultConfig(t *testing.T) {
	old := defaultConfigPath
	defaultConfigPath = "soak-short.yaml" // 当前包目录内存在该文件
	defer func() { defaultConfigPath = old }()

	args := buildArgs(nil)
	if len(args) != 2 || args[0] != configFlagName || args[1] != "soak-short.yaml" {
		t.Fatalf("未显式指定 -config 时应注入默认配置: %v", args)
	}

	explicit := []string{"-config", "custom.yaml", "-soak-duration=10s"}
	got := buildArgs(explicit)
	if len(got) != len(explicit) {
		t.Fatalf("显式 -config 不应被改写: %v", got)
	}

	equals := []string{"-config=custom.yaml"}
	if got := buildArgs(equals); len(got) != 1 || got[0] != "-config=custom.yaml" {
		t.Fatalf("-config=... 形式不应被改写: %v", got)
	}

	other := []string{"-soak-duration=10s"}
	if got := buildArgs(other); len(got) != 3 || got[0] != configFlagName {
		t.Fatalf("其他参数前应注入默认配置: %v", got)
	}
}
