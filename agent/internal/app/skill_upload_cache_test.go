package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// countingUploader 记录上传调用次数，exists=false 表示 Backend 首次接收该归档。
type countingUploader struct {
	calls  int
	exists bool
}

func (c *countingUploader) Upload(context.Context, inventory.SkillArchive) (bool, error) {
	c.calls++
	return c.exists, nil
}

// unauthorizedUploader 模拟被拒绝的上传：错误必须保留为未确认状态。
type unauthorizedUploader struct{ calls int }

func (c *unauthorizedUploader) Upload(context.Context, inventory.SkillArchive) (bool, error) {
	c.calls++
	return false, inventory.ErrUnauthorized
}

func newSkillTestApp() *App {
	return &App{logger: slog.New(slog.DiscardHandler)}
}

func writeSkillFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestUploadSkillArchivesSkipsUnchangedSkill 验证内容未变化时第二轮不再归档/上传，
// 且跳过的资产仍是上次确认的 uploaded 状态。
func TestUploadSkillArchivesSkipsUnchangedSkill(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, "skills", "demo")
	skillMD := writeSkillFile(t, skillDir, "SKILL.md", []byte("---\nname: demo\ndescription: d\n---\n"))
	up := &countingUploader{}
	app := newSkillTestApp()
	cachePath := filepath.Join(root, "skill-upload-cache.json")
	cache, err := loadSkillUploadCache(cachePath, 64)
	if err != nil {
		t.Fatal(err)
	}
	assets := []inventory.Asset{{
		AssetID: "skill-demo", AssetType: inventory.AssetSkill, SourcePath: skillMD,
	}}

	if got := app.uploadSkillArchives(context.Background(), assets, skillUploadOptions{uploader: up, cache: cache}); got != 1 {
		t.Fatalf("首次应上传 1 个，实际 %d", got)
	}
	if up.calls != 1 {
		t.Fatalf("首发 calls=%d", up.calls)
	}
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}

	// 重新加载缓存，模拟下一轮发现循环。
	reloaded, err := loadSkillUploadCache(cachePath, 64)
	if err != nil {
		t.Fatal(err)
	}
	up.calls = 0
	assets[0].ContentHash, assets[0].ContentState, assets[0].Version = "", "", ""
	if got := app.uploadSkillArchives(context.Background(), assets, skillUploadOptions{uploader: up, cache: reloaded}); got != 0 {
		t.Fatalf("内容未变应跳过上传，实际上传 %d", got)
	}
	if up.calls != 0 {
		t.Fatalf("uploader 被调用 %d 次", up.calls)
	}
	if assets[0].ContentHash == "" || assets[0].ContentState != "uploaded" {
		t.Fatalf("应从缓存回填哈希与状态: %+v", assets[0])
	}
	if len(assets[0].Version) != 12 {
		t.Fatalf("Version=%q，期望归档哈希前缀", assets[0].Version)
	}
}

// TestUploadSkillArchivesFailureIsNotCached 验证失败不会被记成 uploaded：
// 下一轮仍然重试，资产保持未确认状态。
func TestUploadSkillArchivesFailureIsNotCached(t *testing.T) {
	root := t.TempDir()
	skillMD := writeSkillFile(t, filepath.Join(root, "skills", "demo"), "SKILL.md", []byte("---\nname: demo\n---\n"))
	up := &unauthorizedUploader{}
	app := newSkillTestApp()
	cache, err := loadSkillUploadCache(filepath.Join(root, "cache.json"), 64)
	if err != nil {
		t.Fatal(err)
	}
	assets := []inventory.Asset{{
		AssetID: "skill-demo", AssetType: inventory.AssetSkill, SourcePath: skillMD, ContentState: "pending_upload",
	}}
	for i := 0; i < 2; i++ {
		app.uploadSkillArchives(context.Background(), assets, skillUploadOptions{uploader: up, cache: cache})
	}
	if up.calls != 2 {
		t.Fatalf("失败后下一轮必须重试，calls=%d", up.calls)
	}
	if assets[0].ContentState != "pending_upload" {
		t.Fatalf("失败后状态=%q，不能标记已上传", assets[0].ContentState)
	}
	fingerprint, err := skillDirFingerprint(filepath.Dir(skillMD))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Lookup(skillAssetCacheKey(assets[0]), fingerprint); ok {
		t.Fatal("失败的上传不应写入缓存条目")
	}
}

// TestUploadSkillArchivesSkipsUnchangedHome 验证 home 级聚合指纹命中后整轮
// 不再归档/上传，并持久化 home 条目。
func TestUploadSkillArchivesSkipsUnchangedHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "userhome")
	aMD := writeSkillFile(t, filepath.Join(home, "skills", "a"), "SKILL.md", []byte("---\nname: a\n---\n"))
	bMD := writeSkillFile(t, filepath.Join(home, "skills", "b"), "SKILL.md", []byte("---\nname: b\n---\n"))
	app := newSkillTestApp()
	app.config.Discovery.UserHomesGlob = filepath.Join(root, "*")
	up := &countingUploader{}
	cachePath := filepath.Join(root, "skill-upload-cache.json")
	cache, err := loadSkillUploadCache(cachePath, 64)
	if err != nil {
		t.Fatal(err)
	}
	assets := []inventory.Asset{
		{AssetID: "skill-a", AssetType: inventory.AssetSkill, SourcePath: aMD},
		{AssetID: "skill-b", AssetType: inventory.AssetSkill, SourcePath: bMD},
	}
	if got := app.uploadSkillArchives(context.Background(), assets, skillUploadOptions{uploader: up, cache: cache}); got != 2 {
		t.Fatalf("首次应上传 2 个，实际 %d", got)
	}
	if up.calls != 2 {
		t.Fatalf("首发 calls=%d", up.calls)
	}
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	var file maintenanceSkillUploadCacheFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	homeEntries := 0
	for key := range file.Entries {
		if strings.HasPrefix(key, homeCacheKey) {
			homeEntries++
		}
	}
	if homeEntries != 1 {
		t.Fatalf("应持久化 1 条 home 指纹，实际 %d (%v)", homeEntries, file.Entries)
	}

	reloaded, err := loadSkillUploadCache(cachePath, 64)
	if err != nil {
		t.Fatal(err)
	}
	up.calls = 0
	assets[0].ContentHash, assets[0].ContentState = "", ""
	assets[1].ContentHash, assets[1].ContentState = "", ""
	if got := app.uploadSkillArchives(context.Background(), assets, skillUploadOptions{uploader: up, cache: reloaded}); got != 0 {
		t.Fatalf("home 未变化应跳过上传，实际 %d", got)
	}
	if up.calls != 0 {
		t.Fatalf("uploader 被调用 %d 次", up.calls)
	}
	for _, asset := range assets {
		if asset.ContentState != "uploaded" || asset.ContentHash == "" {
			t.Fatalf("home 命中后应从缓存回填: %+v", asset)
		}
	}
}

// TestSkillUploadCacheEvictsOverCap 验证落盘前按容量上限淘汰。
func TestSkillUploadCacheEvictsOverCap(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "cache.json")
	cache, err := loadSkillUploadCache(cachePath, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		cache.Record(fmt.Sprintf("skill-%d", i), "fp", "sha", skillCacheStateUploaded)
	}
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadSkillUploadCache(cachePath, 2)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Len() > 2 {
		t.Fatalf("entries=%d 超过上限", reloaded.Len())
	}
}

// TestSkillDirFingerprintDetectsChanges 验证指纹随文件大小/mtime 变化。
func TestSkillDirFingerprintDetectsChanges(t *testing.T) {
	dir := t.TempDir()
	path := writeSkillFile(t, dir, "SKILL.md", []byte("one"))
	first, err := skillDirFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("two-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	second, err := skillDirFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("内容/时间变化后指纹必须变化")
	}
}

// TestSkillDirFingerprintTruncates 验证条目上限生效，且截断指纹带显式前缀，
// 调用方不会把部分哈希当成“未变化”。
func TestSkillDirFingerprintTruncates(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < maxFingerprintEntries+1; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint, err := skillDirFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fingerprint, truncatedFingerprintPrefix) {
		t.Fatalf("超过条目上限的指纹应带截断前缀，实际 %q", fingerprint)
	}
}

// TestSkillUploadCachePathMatchesMaintenance 验证复用维护清理器定义的路径，
// 不产生第二个缓存文件。
func TestSkillUploadCachePathMatchesMaintenance(t *testing.T) {
	app := &App{config: config.Config{State: config.StateConfig{PolicyCacheFile: filepath.Join("state", "policy.json")}}}
	want := filepath.Join("state", maintenanceSkillUploadCacheName)
	if got := app.skillUploadCachePath(); got != want {
		t.Fatalf("缓存路径=%q，期望 %q", got, want)
	}
}
