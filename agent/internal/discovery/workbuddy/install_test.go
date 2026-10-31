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
}
