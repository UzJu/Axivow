package workbuddy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestInstallDetectsAppAndVersion(t *testing.T) {
	home := t.TempDir()
	apps := t.TempDir()
	app := filepath.Join(apps, "WorkBuddy.app")
	writeFixture(t, filepath.Join(app, "cli", "product.json"), `{"genieVersion":"5.7.6"}`)

	opts := testOptions(home)
	opts.installGlobs = []string{filepath.Join(apps, "WorkBuddy*.app")}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("安装与版本探测成功时快照应完整")
	}

	key := "workbuddy:install:app:" + shortFingerprint(app)
	asset := findAsset(t, snap, inventory.AssetAgent, key)
	if asset.ProductVersion != "5.7.6" {
		t.Fatalf("版本 = %q", asset.ProductVersion)
	}
	if asset.AgentProduct != "workbuddy" {
		t.Fatalf("AgentProduct = %q", asset.AgentProduct)
	}
	if asset.Metadata["install_path"] != app {
		t.Fatalf("install_path = %+v", asset.Metadata["install_path"])
	}
	// .app 是唯一安装表面；不得被标记为 install_evidence=false。
	if asset.Metadata["install_evidence"] == false {
		t.Fatalf(".app 安装资产必须作为安装表面: %+v", asset.Metadata)
	}
}

func TestInstallMissingVersionFileIsComplete(t *testing.T) {
	home := t.TempDir()
	apps := t.TempDir()
	app := filepath.Join(apps, "WorkBuddy AI.app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}

	opts := testOptions(home)
	opts.installGlobs = []string{filepath.Join(apps, "WorkBuddy*.app")}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("缺少 product.json 不属于读取失败")
	}
	asset := findAsset(t, snap, inventory.AssetAgent, "workbuddy:install:app:"+shortFingerprint(app))
	if asset.Metadata["version_source_missing"] != true {
		t.Fatalf("version_source_missing = %+v", asset.Metadata["version_source_missing"])
	}
}

func TestInstallVersionParseFailureIsIncomplete(t *testing.T) {
	home := t.TempDir()
	apps := t.TempDir()
	app := filepath.Join(apps, "WorkBuddy.app")
	writeFixture(t, filepath.Join(app, "cli", "product.json"), `{"genieVersion":`)

	opts := testOptions(home)
	opts.installGlobs = []string{filepath.Join(apps, "WorkBuddy*.app")}
	snap := Discover(context.Background(), opts)
	if snap.Complete {
		t.Fatal("无法解析的 product.json 应使快照不完整")
	}
	asset := findAsset(t, snap, inventory.AssetAgent, "workbuddy:install:app:"+shortFingerprint(app))
	if _, ok := asset.Metadata["version_error"]; !ok {
		t.Fatalf("应记录 version_error: %+v", asset.Metadata)
	}
}

func TestDataRootEvidence(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".workbuddy"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("数据根存在但为空属于成功的空发现")
	}
	asset := findAsset(t, snap, inventory.AssetAgent, "workbuddy:install:data:.workbuddy")
	if asset.Metadata["kind"] != "data_root" {
		t.Fatalf("kind = %+v", asset.Metadata["kind"])
	}
	// 数据根只证明使用过 WorkBuddy，不是安装点。
	if asset.Metadata["install_evidence"] != false {
		t.Fatalf("数据根不得作为安装表面: %+v", asset.Metadata)
	}
}

// TestInstallRecordsConfigDirEnvEvidence 验证配置目录环境变量只作为发现证据：
// 记录名称、路径与存在性，但不改变安装目标、不创建数据根。
func TestInstallRecordsConfigDirEnvEvidence(t *testing.T) {
	home := t.TempDir()
	configDir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "absent")

	opts := testOptions(home)
	opts.getenv = func(name string) string {
		switch name {
		case "CODEBUDDY_CONFIG_DIR":
			return configDir
		case "WORKBUDDY_DIR":
			return missing
		default:
			return ""
		}
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("环境变量证据读取成功时应为完整快照")
	}

	asset := findAsset(t, snap, inventory.AssetAgent, "workbuddy:install:config_dir_env")
	if asset.Metadata["install_target"] != false {
		t.Fatalf("install_target = %+v", asset.Metadata["install_target"])
	}
	if asset.Metadata["install_evidence"] != false {
		t.Fatalf("环境变量证据不得作为安装表面: %+v", asset.Metadata)
	}
	paths, ok := asset.Metadata["config_dir_env"].(map[string]any)
	if !ok {
		t.Fatalf("config_dir_env = %#v", asset.Metadata["config_dir_env"])
	}
	if paths["CODEBUDDY_CONFIG_DIR"] != configDir || paths["WORKBUDDY_DIR"] != missing {
		t.Fatalf("config_dir_env = %#v", paths)
	}
	if _, ok := paths["WORKBUDDY_CONFIG_DIR"]; ok {
		t.Fatal("未设置的变量不应出现在 config_dir_env")
	}
	exists, ok := asset.Metadata["config_dir_exists"].(map[string]any)
	if !ok {
		t.Fatalf("config_dir_exists = %#v", asset.Metadata["config_dir_exists"])
	}
	if exists["CODEBUDDY_CONFIG_DIR"] != true {
		t.Fatalf("已存在目录的 config_dir_exists = %#v", exists["CODEBUDDY_CONFIG_DIR"])
	}
	if exists["WORKBUDDY_DIR"] != false {
		t.Fatalf("不存在目录的 config_dir_exists = %#v", exists["WORKBUDDY_DIR"])
	}

	// 环境变量不是安装目标：不得因此创建数据根或写入任何目录。
	for _, root := range []string{".workbuddy", ".workbuddy-ai"} {
		if _, err := os.Stat(filepath.Join(home, root)); !os.IsNotExist(err) {
			t.Fatalf("发现过程不得创建数据根 %s: %v", root, err)
		}
	}
}
