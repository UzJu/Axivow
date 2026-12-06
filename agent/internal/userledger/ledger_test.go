package userledger_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/userledger"
)

func TestLoadMissingFileIsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user-integrations.json")
	ledger, err := userledger.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ledger == nil || ledger.Users == nil || len(ledger.Users) != 0 {
		t.Fatalf("缺失文件应返回空 ledger: %+v", ledger)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := userledger.Path(t.TempDir())
	ledger := &userledger.Ledger{Users: map[string]*userledger.User{}}
	home := "/home/alice"
	user := ledger.UserFor(home)
	product := user.ProductFor("claude-code")
	product.Detected = true
	product.Installed = true
	product.LastInstallAt = time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	user.HelperInstalled = true
	user.LastRepairAt = product.LastInstallAt
	ledger.LastRunAt = product.LastInstallAt

	if err := userledger.Save(path, ledger); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("权限 = %o, want 600", info.Mode().Perm())
	}

	loaded, err := userledger.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Version != 1 {
		t.Fatalf("Version = %d, want 1", loaded.Version)
	}
	got := loaded.Users[home]
	if got == nil {
		t.Fatalf("缺少 home 记录: %+v", loaded.Users)
	}
	if !got.HelperInstalled || !got.Products["claude-code"].Installed {
		t.Fatalf("往返后状态丢失: %+v", got)
	}
	if !loaded.LastRunAt.Equal(ledger.LastRunAt) {
		t.Fatalf("LastRunAt = %v, want %v", loaded.LastRunAt, ledger.LastRunAt)
	}
}

func TestLoadRejectsCorruptLedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user-integrations.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := userledger.Load(path); err == nil {
		t.Fatalf("损坏的 ledger 应报错")
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	if !userledger.Due(nil, time.Minute, now) {
		t.Fatalf("空 ledger 应到期")
	}
	ledger := &userledger.Ledger{}
	if !userledger.Due(ledger, time.Minute, now) {
		t.Fatalf("零 LastRunAt 应到期")
	}
	ledger.LastRunAt = now.Add(-30 * time.Second)
	if userledger.Due(ledger, time.Minute, now) {
		t.Fatalf("30s < 60s 不应到期")
	}
	ledger.LastRunAt = now.Add(-time.Minute)
	if !userledger.Due(ledger, time.Minute, now) {
		t.Fatalf("达到间隔应到期")
	}
}

func TestShouldReportGapThrottlesByReason(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	user := &userledger.User{}
	if !user.ShouldReportGap("user_hook_missing", time.Minute, now) {
		t.Fatalf("首次应上报")
	}
	if user.ShouldReportGap("user_hook_missing", time.Minute, now.Add(30*time.Second)) {
		t.Fatalf("节流窗口内不应重复上报")
	}
	if !user.ShouldReportGap("user_helper_missing", time.Minute, now.Add(30*time.Second)) {
		t.Fatalf("不同 reason 应独立节流")
	}
	if !user.ShouldReportGap("user_hook_missing", time.Minute, now.Add(2*time.Minute)) {
		t.Fatalf("超过节流窗口应再次上报")
	}
}

func TestUserForRepairsNilMaps(t *testing.T) {
	ledger := &userledger.Ledger{}
	user := ledger.UserFor("/home/bob")
	if user.Products == nil || user.GapAt == nil {
		t.Fatalf("UserFor 应初始化 map: %+v", user)
	}
	product := user.ProductFor("claude-code")
	if product == nil {
		t.Fatalf("ProductFor 应创建记录")
	}
	if got := user.ProductFor("claude-code"); got != product {
		t.Fatalf("同一产品应返回同一记录")
	}
}

func TestSaveNilLedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user-integrations.json")
	if err := userledger.Save(path, nil); err != nil {
		t.Fatalf("Save(nil): %v", err)
	}
	loaded, err := userledger.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Version != 1 || loaded.Users == nil {
		t.Fatalf("nil ledger 应保存为空 ledger: %+v", loaded)
	}
}
