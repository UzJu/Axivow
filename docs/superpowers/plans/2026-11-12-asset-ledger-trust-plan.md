# 资产台账可信化开发计划（Phase 1：可观测性）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让资产台账能回答“这台终端的每类资产是否采全、为什么没采到”，并把多用户与 Windows 安装采集的默认缺口补上。

**Architecture:** 采集侧把“发现范围（scope）”从快照附属信息提升为一等公民：产品 adapter 上报的 scope 不再在 app 层被丢弃，每个不完整 scope 必须带可定位原因；配置侧按平台默认枚举真实用户 home；Windows 下所有 CLI 型产品复用同一套可执行文件/全局包路径解析。后端与前端只消费既有字段，不新增协议字段、不做表结构变更。

**Tech Stack:** Go 1.26（标准库优先）、gRPC + Protobuf、React + Umi Max + antd v6、Vitest。

**Spec:** 本会话 2026-11-12 的四份审计结论：
- Agent 采集覆盖矩阵（`agent/internal/discovery/` 全量代码审计）
- Backend 台账存储与生命周期审计（`backend/internal/{inventory,storage/postgres,transport}`）
- 前端台账呈现审计（`frontend/src/components/AIInventory`、`pages/assets`、`pages/endpoints`）
- 现场数据审计（14 台终端 API 实测：在线 1822 条资产仅 0.49% 有版本；323 条不完整 scope 仅 0.93% 有可定位原因）

## Global Constraints

- 面向用户的 CLI 与文档默认中文；代码标识符、协议字段保留原文。
- Go 代码使用 `gofmt`；验证命令为 `go test ./...`、`go vet ./...` 与目标平台构建。
- 不在 Agent 中读取环境变量做配置（`CLAUDE_CONFIG_DIR` 属于第三方产品自身的环境约定，仅用于解析该产品配置目录，且只对当前用户生效）。
- 禁止使用 `git worktree`；禁止用 `sed` 修改文件。
- Agent/Backend 不得互相 import 内部包；跨进程协议只在 `api/` 变更。本阶段**不修改 proto**。
- Agent 配置只能来自显式 YAML；新增字段必须同时更新 Go 类型、`configs/agent.yaml`、严格校验与 `agent/CLAUDE.md`。
- Windows 行为不得在开发机用真实用户环境验证；实机验证只在专用虚拟机执行，其余用注入路径/合成目录的单元测试覆盖。
- 前端涉及 antd 组件前必须用 antd MCP 查询；`npx biome check` 与 `npx tsc --noEmit` 必须通过。
- 工作区可能被其他会话并发修改：只改本计划列出的文件，不改未分配文件。

---

## 现状与目标

现场审计的核心事实：

| 现象 | 数据 | 本计划对应任务 |
| --- | --- | --- |
| 不完整 scope 无法定位原因 | 323 条中仅 3 条有细粒度原因 | Task 2 |
| 产品自带 scope 被丢弃 | Cline 的 Documents/Desktop unknown 到不了后端 | Task 1 |
| 多用户默认不扫描 | `user_homes_glob` 为空时只扫服务账户 home | Task 3 |
| Windows 安装漏采 | Codex/Cursor/OpenClaw/Hermes/Kilo 只查 Unix 路径与 PATH | Task 4 |
| Claude Code 表面覆盖不足 | 无 `CLAUDE_CONFIG_DIR`、无 JetBrains、VS Code 变体少 2 个 | Task 5 |
| “0 缺口”与“未上报”同形 | 终端列表无覆盖列，`CoveragePill` 0 态文案含糊 | Task 6 |

**本阶段不解决**（Phase 2/3，另行出计划）：资产快照历史与 `removed_at`、内容寻址资产身份、MCP 工具主动采集、计数口径统一、Skill 分页。

---

## 文件结构

| 文件 | 职责 | 变更 |
| --- | --- | --- |
| `agent/internal/app/discovery.go` | 组装每个产品的快照、scope 与原因 | 修改 |
| `agent/internal/app/discovery_scope_merge_test.go` | scope 合并与原因生成测试 | 新建 |
| `agent/internal/config/config.go` | 多用户枚举默认值 | 修改 |
| `agent/internal/config/config_test.go` | 平台默认 glob 测试 | 修改 |
| `agent/internal/discovery/execpaths/execpaths.go` | 跨平台 bin/全局包路径与可执行判定 | 新建 |
| `agent/internal/discovery/execpaths/execpaths_test.go` | 上述逻辑的纯函数测试 | 新建 |
| `agent/internal/discovery/{codex,kilocode,cursor}`、`agent/internal/adapter/{openclaw,hermes}` | 接入共享路径解析 | 修改 |
| `agent/internal/discovery/claudecode/*`、`agent/internal/adapter/claudecode/*` | `CLAUDE_CONFIG_DIR` 与 IDE 表面 | 修改 |
| `configs/agent.yaml` | 新配置项与注释 | 修改 |
| `frontend/src/components/AIInventory/model.ts` | 覆盖状态派生 | 修改 |
| `frontend/src/components/AIInventory/service.ts` | 目录数据携带 scopes | 修改 |
| `frontend/src/pages/endpoints/index.tsx` | 终端列表覆盖列 | 修改 |
| `frontend/src/components/AIInventory/index.tsx` | 覆盖文案 | 修改 |

---

## Phase 1 任务

### Task 1: 合并产品级发现范围

**Files:**
- Modify: `agent/internal/app/discovery.go`（`discoverySnapshots` 内 home 循环与 `snap.Scopes` 赋值）
- Test: `agent/internal/app/discovery_scope_merge_test.go`

**Interfaces:**
- Produces: `func mergeScopeResults(base []inventory.ScopeResult, extra ...inventory.ScopeResult) []inventory.ScopeResult`
- Consumes: `inventory.ScopeResult`（`ScopeKey/Kind/Path/Complete/AssetCount/Reason`，定义在 `agent/internal/inventory/asset.go:59-67`）

- [ ] **Step 1: 写失败测试**

```go
package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestMergeScopeResultsKeepsProductScopes(t *testing.T) {
	base := []inventory.ScopeResult{
		{ScopeKey: "home:/Users/a", Kind: "home", Path: "/Users/a", Complete: true, AssetCount: 2},
	}
	extra := []inventory.ScopeResult{
		{ScopeKey: "cline-documents", Kind: "activity", Path: "/Users/a/Documents", Complete: false, Reason: "无法确定用户 Documents 目录"},
		{ScopeKey: "home:/Users/a", Kind: "home", Path: "/Users/a", Complete: false, Reason: "部分来源读取失败"},
	}

	got := mergeScopeResults(base, extra...)
	if len(got) != 2 {
		t.Fatalf("scope 数 = %d，期望 2", len(got))
	}
	byKey := map[string]inventory.ScopeResult{}
	for _, scope := range got {
		byKey[scope.ScopeKey] = scope
	}
	if _, ok := byKey["cline-documents"]; !ok {
		t.Fatal("产品级 scope 被丢弃")
	}
	if byKey["home:/Users/a"].Complete {
		t.Fatal("同名 scope 应以产品上报结果为准")
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/app -run TestMergeScopeResultsKeepsProductScopes -v`
Expected: FAIL，`undefined: mergeScopeResults`

- [ ] **Step 3: 实现合并函数**

```go
// mergeScopeResults 合并 app 层构造的 home/project scope 与产品自带的 scope。
// 同名 scope 以产品上报为准：产品更清楚自己的表面是否完整。
func mergeScopeResults(base []inventory.ScopeResult, extra ...inventory.ScopeResult) []inventory.ScopeResult {
	byKey := make(map[string]inventory.ScopeResult, len(base)+len(extra))
	order := make([]string, 0, len(base)+len(extra))
	add := func(scope inventory.ScopeResult) {
		if scope.ScopeKey == "" {
			return
		}
		if _, ok := byKey[scope.ScopeKey]; !ok {
			order = append(order, scope.ScopeKey)
		}
		byKey[scope.ScopeKey] = scope
	}
	for _, scope := range base {
		add(scope)
	}
	for _, scope := range extra {
		add(scope)
	}
	out := make([]inventory.ScopeResult, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}
```

- [ ] **Step 4: 在快照组装处接入**

`discoverySnapshots` 的 home 循环中收集产品 scope：

```go
		var productScopes []inventory.ScopeResult
		for _, home := range homes {
			found := agentAdapter.Discover(context.Background(), home, workspaces)
			if !found.Complete {
				snap.Complete = false
			}
			snap.Assets = append(snap.Assets, found.Assets...)
			productScopes = append(productScopes, found.Scopes...)
			addScope(scopeMetaByKey, "home:"+filepath.Clean(home), "home", home, found.Complete)
			// ...workspace 循环保持不变
		}
```

并把赋值改为：

```go
		snap.Scopes = mergeScopeResults(buildScopeResults(scopeMetaByKey, snap.Assets), productScopes...)
```

- [ ] **Step 5: 运行相关测试**

Run: `go test ./agent/internal/app/... ./agent/internal/discovery/cline/...`
Expected: PASS（既有 `TestDiscoverySnapshotsPerProduct` 不应失败）

- [ ] **Step 6: 提交**

```bash
git add agent/internal/app/discovery.go agent/internal/app/discovery_scope_merge_test.go
git commit -m "feat(agent): keep product discovery scopes in inventory snapshots"
```

### Task 2: 让每个不完整 scope 带可定位原因

**Files:**
- Modify: `agent/internal/app/discovery.go`（`buildScopeResults`）
- Test: `agent/internal/app/discovery_scope_merge_test.go`

**Interfaces:**
- Produces: `func scopeReason(assets []inventory.Asset, scope inventory.ScopeResult) string`
- Consumes: `inventory.Asset.PermissionState`、`SourcePath`

- [ ] **Step 1: 写失败测试**

```go
func TestScopeReasonNamesUnreadableSources(t *testing.T) {
	assets := []inventory.Asset{
		{AssetType: inventory.AssetPrompt, SourcePath: "/Users/a/Desktop/agent/AGENTS.md", SourceScope: "claude-code", PermissionState: inventory.PermissionDenied},
		{AssetType: inventory.AssetMCPServer, SourcePath: "/Users/a/.claude/settings.json", SourceScope: "claude-code", PermissionState: inventory.PermissionUnsupported},
		{AssetType: inventory.AssetSkill, SourcePath: "/Users/a/.claude/skills/x", SourceScope: "claude-code", PermissionState: inventory.PermissionObserved},
	}
	scope := inventory.ScopeResult{Kind: "home", Path: "/Users/a", Complete: false}

	reason := scopeReason(assets, scope)
	if !strings.Contains(reason, "permission_denied") || !strings.Contains(reason, "AGENTS.md") {
		t.Fatalf("原因未定位到来源：%q", reason)
	}
	if strings.Contains(reason, "skills/x") {
		t.Fatalf("可读资产不应出现在原因里：%q", reason)
	}
}

func TestScopeReasonCompleteScopeIsEmpty(t *testing.T) {
	if got := scopeReason(nil, inventory.ScopeResult{Path: "/Users/a", Complete: true}); got != "" {
		t.Fatalf("完整 scope 不应带原因，得到 %q", got)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/app -run TestScopeReason -v`
Expected: FAIL，`undefined: scopeReason`

- [ ] **Step 3: 实现原因生成**

```go
// scopeReason 把一个不完整 scope 的原因定位到具体来源。只统计该 scope 路径下
// 权限不足/不支持的资产，最多列 3 条，避免把整份快照变成日志。
func scopeReason(assets []inventory.Asset, scope inventory.ScopeResult) string {
	if scope.Complete {
		return ""
	}
	root := filepath.Clean(scope.Path)
	prefix := root + string(filepath.Separator)
	var parts []string
	for _, asset := range assets {
		if asset.PermissionState == "" || asset.PermissionState == inventory.PermissionObserved {
			continue
		}
		path := filepath.Clean(asset.SourcePath)
		if path == "." || path == "" || (path != root && !strings.HasPrefix(path, prefix)) {
			continue
		}
		parts = append(parts, string(asset.PermissionState)+" "+path)
		if len(parts) == 3 {
			break
		}
	}
	if len(parts) == 0 {
		return "来源不完整：部分文件读取失败或格式不支持，未产出可定位条目"
	}
	return "不可读来源：" + strings.Join(parts, "；")
}
```

- [ ] **Step 4: 接入 `buildScopeResults`**

```go
		if !meta.complete {
			result.Reason = scopeReason(assets, result)
		}
```

- [ ] **Step 5: 运行测试**

Run: `go test ./agent/internal/app/...`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add agent/internal/app/discovery.go agent/internal/app/discovery_scope_merge_test.go
git commit -m "feat(agent): explain incomplete discovery scopes with concrete sources"
```

### Task 3: 多用户 home 默认枚举

**Files:**
- Modify: `agent/internal/config/config.go`（`DiscoveryConfig`、`applyDefaults`、`DefaultUserHomesGlob`）
- Modify: `agent/internal/app/discovery.go`（`DiscoveryHomes`）
- Modify: `configs/agent.yaml`
- Test: `agent/internal/config/config_test.go`、`agent/internal/app/app_internal_test.go`

**Interfaces:**
- Produces: `func DefaultUserHomesGlob(goos string) string`
- Produces: `DiscoveryConfig.EnumerateUserHomes *bool`（YAML `enumerate_user_homes`，缺省 true）
- Consumes: `config.Discovery.UserHomesGlob`（显式覆盖，优先于平台默认）

- [ ] **Step 1: 写失败测试（平台默认值）**

```go
func TestDefaultUserHomesGlobByPlatform(t *testing.T) {
	cases := map[string]string{
		"darwin":  "/Users/*",
		"linux":   "/home/*",
		"windows": `C:\Users\*`,
	}
	for goos, want := range cases {
		if got := DefaultUserHomesGlob(goos); got != want {
			t.Fatalf("%s: glob = %q，期望 %q", goos, got, want)
		}
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/config -run TestDefaultUserHomesGlobByPlatform -v`
Expected: FAIL，`undefined: DefaultUserHomesGlob`

- [ ] **Step 3: 实现配置项**

`DiscoveryConfig` 增加字段：

```go
	// EnumerateUserHomes scans every real user home on the machine when
	// user_homes_glob is empty. A machine service runs as root/SYSTEM, so
	// without this only the service account's home is scanned. nil uses the
	// default (true); an explicit false scans only the daemon's own home.
	EnumerateUserHomes *bool `yaml:"enumerate_user_homes"`
```

新增函数：

```go
// DefaultUserHomesGlob returns the platform's per-user home pattern.
func DefaultUserHomesGlob(goos string) string {
	switch goos {
	case "windows":
		return `C:\Users\*`
	case "darwin":
		return "/Users/*"
	default:
		return "/home/*"
	}
}
```

`applyDefaults` 追加：

```go
	if c.Discovery.EnumerateUserHomes == nil {
		enabled := true
		c.Discovery.EnumerateUserHomes = &enabled
	}
```

- [ ] **Step 4: 让 `DiscoveryHomes` 使用默认 glob**

```go
	if cfg != nil {
		glob := cfg.Discovery.UserHomesGlob
		if glob == "" {
			enabled := cfg.Discovery.EnumerateUserHomes == nil || *cfg.Discovery.EnumerateUserHomes
			if enabled {
				glob = DefaultUserHomesGlob(runtime.GOOS)
			}
		}
		if glob != "" {
			matches, err := filepath.Glob(glob)
			// 既有错误处理保持不变
		}
	}
```

`agent/internal/app/discovery.go` 需新增 `runtime` import。

- [ ] **Step 5: 更新配置样例与文档**

`configs/agent.yaml` 的 `discovery` 段：

```yaml
  # 机器服务以 root/SYSTEM 运行时，默认为每个真实用户 home 做用户级扫描。
  # false 时只扫描服务账户自己的 home。
  enumerate_user_homes: true
  # 可选：显式覆盖用户 home 的 glob；为空时按平台默认
  # （macOS /Users/*、Linux /home/*、Windows C:\Users\*）。
  user_homes_glob: ""
```

同步更新 `agent/CLAUDE.md` 对应说明。

- [ ] **Step 6: 补一个行为测试**

在 `app_internal_test.go` 增加：`enumerate_user_homes=false` 且 glob 为空时，`DiscoveryHomes(&cfg)` 只包含当前用户 home（用 `os.UserHomeDir` 与实际结果比对，不依赖宿主机其他账户）。

- [ ] **Step 7: 运行测试**

Run: `go test ./agent/internal/config/... ./agent/internal/app/...`
Expected: PASS

- [ ] **Step 8: 提交**

```bash
git add agent/internal/config/config.go agent/internal/config/config_test.go agent/internal/app/discovery.go agent/internal/app/app_internal_test.go configs/agent.yaml agent/CLAUDE.md
git commit -m "feat(agent): enumerate every user home by default"
```

### Task 4.1: 新增跨平台路径解析包

**Files:**
- Create: `agent/internal/discovery/execpaths/execpaths.go`
- Test: `agent/internal/discovery/execpaths/execpaths_test.go`

**Interfaces:**
- Produces: `BinDirs(home, goos string) []string`
- Produces: `NodeModuleRoots(home, goos string) []string`
- Produces: `Candidates(dir, name, goos string) []string`
- Produces: `IsExecutable(path, goos string) bool`

- [ ] **Step 1: 写失败测试**

```go
package execpaths

import (
	"path/filepath"
	"testing"
)

func TestBinDirsIncludeWindowsNPM(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, "AppData", "Roaming", "npm")
	for _, dir := range BinDirs(home, "windows") {
		if dir == want {
			return
		}
	}
	t.Fatalf("Windows npm bin 目录缺失：%v", BinDirs(home, "windows"))
}

func TestCandidatesOnWindowsCoverShims(t *testing.T) {
	got := Candidates(`C:\Users\a\AppData\Roaming\npm`, "codex", "windows")
	for _, want := range []string{"codex.exe", "codex.cmd", "codex.bat"} {
		found := false
		for _, got := range got {
			if filepath.Base(got) == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少 %s：%v", want, got)
		}
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/discovery/execpaths -v`
Expected: FAIL，包不存在

- [ ] **Step 3: 实现**

```go
// Package execpaths 统一各产品 CLI 的用户级安装目录解析。机器服务以
// root/SYSTEM 运行时 PATH 不含用户目录，Windows 的全局 npm 安装也位于
// AppData 而非 POSIX 前缀，必须按平台显式枚举。
package execpaths

import (
	"os"
	"path/filepath"
)

// BinDirs 返回按优先级排列的可执行文件目录。
func BinDirs(home, goos string) []string {
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
	}
	if goos == "windows" {
		appData := filepath.Join(home, "AppData", "Roaming")
		localAppData := filepath.Join(home, "AppData", "Local")
		dirs = append(dirs,
			filepath.Join(appData, "npm"),
			filepath.Join(localAppData, "pnpm"),
			filepath.Join(localAppData, "Yarn", "bin"),
			`C:\Program Files\nodejs`,
		)
		for _, pattern := range []string{
			filepath.Join(appData, "nvm", "v*"),
			filepath.Join(localAppData, "pnpm", "global", "*"),
		} {
			if matches, err := filepath.Glob(pattern); err == nil {
				dirs = append(dirs, matches...)
			}
		}
		return dirs
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
}

// NodeModuleRoots 返回全局 node_modules 根目录。
func NodeModuleRoots(home, goos string) []string {
	roots := []string{
		filepath.Join(home, ".local", "lib", "node_modules"),
		filepath.Join(home, ".npm-global", "lib", "node_modules"),
	}
	if goos == "windows" {
		appData := filepath.Join(home, "AppData", "Roaming")
		localAppData := filepath.Join(home, "AppData", "Local")
		roots = append(roots,
			filepath.Join(appData, "npm", "node_modules"),
			filepath.Join(localAppData, "pnpm", "global", "5", "node_modules"),
			filepath.Join(localAppData, "pnpm", "global", "node_modules"),
			filepath.Join(localAppData, "Yarn", "Data", "global", "node_modules"),
			`C:\Program Files\nodejs\node_modules`,
		)
		if matches, err := filepath.Glob(filepath.Join(appData, "nvm", "v*", "node_modules")); err == nil {
			roots = append(roots, matches...)
		}
		return roots
	}
	return append(roots,
		"/opt/homebrew/lib/node_modules",
		"/usr/local/lib/node_modules",
		"/usr/lib/node_modules",
	)
}

// Candidates 列出一个目录下可能的可执行文件名。
func Candidates(dir, name, goos string) []string {
	if goos == "windows" {
		return []string{
			filepath.Join(dir, name+".exe"),
			filepath.Join(dir, name+".cmd"),
			filepath.Join(dir, name+".bat"),
			filepath.Join(dir, name),
		}
	}
	return []string{filepath.Join(dir, name), filepath.Join(dir, name+".exe")}
}

// IsExecutable 按平台规则判断候选文件是否可作为 CLI 执行。
func IsExecutable(path, goos string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}
```

- [ ] **Step 4: 运行测试**

Run: `go test ./agent/internal/discovery/execpaths -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add agent/internal/discovery/execpaths
git commit -m "feat(agent): share cross-platform CLI path resolution"
```

### Task 4.2: 把共享解析接入 Windows 漏采的产品

**Files:**
- Modify: `agent/internal/discovery/codex/discover.go`（`resolveCodexBinary`）
- Modify: `agent/internal/discovery/kilocode/kilocode.go`（`installCandidates`）
- Modify: `agent/internal/discovery/cursor/install.go`（`defaultCursorSystemPaths` 与 `resolveCursorBinary`）
- Modify: `agent/internal/adapter/openclaw/adapter.go`（`resolveOpenClawBinary`）
- Modify: `agent/internal/adapter/hermes/adapter.go`（`resolveHermesBinary`）
- Test: 各包既有 `*_test.go`

**Interfaces:**
- Consumes: `execpaths.BinDirs/Candidates/IsExecutable`

- [ ] **Step 1: 先写一个跨产品行为测试**

在 `agent/internal/discovery/codex/discover_test.go` 新增：

```go
func TestResolveCodexBinaryFindsWindowsNPMShim(t *testing.T) {
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "codex.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := resolveCodexBinary(home, func(string) (string, error) { return "", exec.ErrNotFound })
	if err != nil || path != shim {
		t.Fatalf("path = %q err = %v，期望 %q", path, err, shim)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/discovery/codex -run TestResolveCodexBinaryFindsWindowsNPMShim -v`
Expected: FAIL（找不到 `AppData` 下的 shim）

- [ ] **Step 3: 改造 codex**

```go
	dirs := append(
		execpaths.BinDirs(home, runtime.GOOS),
		filepath.Join(home, ".codex", "bin"),
	)
	for _, dir := range dirs {
		for _, candidate := range execpaths.Candidates(dir, "codex", runtime.GOOS) {
			if execpaths.IsExecutable(candidate, runtime.GOOS) {
				return candidate, nil
			}
		}
	}
```

保留原有 `checkErr` 语义：非 `ErrNotExist` 的 Stat 错误仍记录。

- [ ] **Step 4: 同样改造其余四个产品**

- kilocode：`installCandidates` 改为遍历 `execpaths.BinDirs(home, goruntime.GOOS)` × `binaryFileNames()`。
- cursor：`defaultCursorSystemPaths` 保留为系统路径，用户目录改由 `execpaths.BinDirs` 生成；`resolveCursorBinary` 先 LookPath 再遍历。
- openclaw：删除硬编码候选列表，改用 `execpaths.BinDirs(home, goruntime.GOOS)`。
- hermes：同上，并保留 `~/.hermes/hermes-agent` checkout 的既有判定。

- [ ] **Step 5: 为每个产品补一个 Windows 路径测试**

每个包各加一个与 Step 1 同型的测试（把 `codex.cmd` 换成各自命令名）。运行：

Run: `go test ./agent/internal/discovery/codex ./agent/internal/discovery/kilocode ./agent/internal/discovery/cursor ./agent/internal/adapter/openclaw ./agent/internal/adapter/hermes`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add agent/internal/discovery/codex agent/internal/discovery/kilocode agent/internal/discovery/cursor agent/internal/adapter/openclaw agent/internal/adapter/hermes
git commit -m "fix(agent): detect Windows CLI installs for codex, cursor, kilocode, openclaw and hermes"
```

### Task 4.3: 收敛已有的重复路径逻辑

**Files:**
- Modify: `agent/internal/discovery/cline/install_cli.go`（`cliModuleCandidates`）
- Modify: `agent/internal/discovery/packagejson/packagejson.go`（`versionFromNodeModulesAt`）
- Modify: `agent/internal/adapter/qoder/adapter.go`（`resolveInHomeForOS`、`cliCandidates`）
- Test: 既有测试保持不变

- [ ] **Step 1: 替换实现**

- `cliModuleCandidates(home, goos)` → 对 `execpaths.NodeModuleRoots(home, goos)` 追加包名子目录。
- `versionFromNodeModulesAt` → 直接遍历 `execpaths.NodeModuleRoots`。
- `resolveInHomeForOS` → `execpaths.BinDirs` + `execpaths.Candidates` + `execpaths.IsExecutable`，保留 `ConfigDirName/entry` 这一产品特有目录在最前。

- [ ] **Step 2: 运行全部相关测试**

Run: `go test ./agent/internal/discovery/... ./agent/internal/adapter/qoder/...`
Expected: PASS（现有 Windows 路径测试必须继续通过）

- [ ] **Step 3: 提交**

```bash
git add agent/internal/discovery/cline/install_cli.go agent/internal/discovery/packagejson/packagejson.go agent/internal/adapter/qoder/adapter.go
git commit -m "refactor(agent): reuse shared binary path resolution"
```

### Task 5: Claude Code 配置目录与 IDE 表面

**Files:**
- Modify: `agent/internal/adapter/claudecode`（新增 `ConfigDir(home string) string`）
- Modify: `agent/internal/discovery/claudecode/{settings,mcp,plugins,skills,prompts,memory,endpoints,projects}.go`
- Modify: `agent/internal/discovery/claudecode/install.go`
- Test: `agent/internal/discovery/claudecode/*_test.go`、`agent/internal/adapter/claudecode/*_test.go`

**Interfaces:**
- Produces: `func ConfigDir(home string) string`
- Consumes: `CLAUDE_CONFIG_DIR`（仅当前用户 home 生效，与既有 adapter 能力判定一致）

- [ ] **Step 1: 写配置目录测试**

```go
func TestConfigDirHonoursEnvForCurrentUser(t *testing.T) {
	home := t.TempDir()
	custom := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	if got := ConfigDir(home); got != custom {
		t.Fatalf("ConfigDir = %q，期望 %q", got, custom)
	}
}

func TestConfigDirIgnoresEnvForOtherUsers(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/other-user-claude")
	other := t.TempDir()
	if got := ConfigDir(other); got != filepath.Join(other, ".claude") {
		t.Fatalf("其他用户 home 不应读取当前进程环境：%q", got)
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./agent/internal/adapter/claudecode -run TestConfigDir -v`
Expected: FAIL，`undefined: ConfigDir`

- [ ] **Step 3: 实现并替换硬编码**

```go
// ConfigDir resolves the Claude Code configuration directory for one home.
// CLAUDE_CONFIG_DIR is Claude Code's own contract and is honored only for the
// current user; scanning another user's home must not adopt the daemon's env.
func ConfigDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
			return filepath.Clean(dir)
		}
	}
	return filepath.Join(home, ".claude")
}
```

把 discovery 包中所有 `filepath.Join(home, ".claude")` 替换为 `claudecodeadapter.ConfigDir(home)`。

- [ ] **Step 4: 扩展 VS Code 变体并新增 JetBrains 表面**

`install.go` 的变体列表加入 `.windsurf`、`.vscode-oss`（与 Cline 对齐）。新增 JetBrains 探测：

```go
var jetbrainsRoots = map[string][]string{
	"darwin":  {"Library/Application Support/JetBrains"},
	"windows": {"AppData/Roaming/JetBrains"},
	"linux":   {".local/share/JetBrains"},
}
```

在 `<root>/<Product>/plugins/` 下查找名称含 `claude` 的目录；命中时产出 `asset_type=agent`、`surface=jetbrains`、`install_evidence` 默认 true 的安装资产，版本从插件目录名解析，解析不到时写 `version_unparsed=true`。

- [ ] **Step 5: 测试表面探测**

合成 home：创建 `.vscode-oss/extensions/saoudrizwan...` 之外无关目录与 `AppData/Roaming/JetBrains/IntelliJIdea2026.1/plugins/claude-code-jetbrains-plugin`，断言产出 `surface=jetbrains` 资产且 `agent_product=claude-code`。

- [ ] **Step 6: 运行测试**

Run: `go test ./agent/internal/discovery/claudecode/... ./agent/internal/adapter/claudecode/...`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add agent/internal/adapter/claudecode agent/internal/discovery/claudecode
git commit -m "feat(agent): discover Claude Code config dir and IDE surfaces"
```

### Task 6: 终端列表显示采集覆盖状态

**Files:**
- Modify: `frontend/src/components/AIInventory/model.ts`
- Modify: `frontend/src/components/AIInventory/service.ts`
- Modify: `frontend/src/pages/endpoints/index.tsx`
- Modify: `frontend/src/components/AIInventory/index.tsx`（`CoveragePill` 中性态文案）
- Test: `frontend/src/components/AIInventory/model.test.ts`

**Interfaces:**
- Produces: `type EndpointCoverageState = 'complete' | 'partial' | 'unknown'`
- Produces: `function endpointCoverageState(scopes: DiscoveryScope[] | undefined): EndpointCoverageState`
- Extends: `CatalogEndpoint` 增加 `scopes?: DiscoveryScope[]`

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import { endpointCoverageState } from './model';

describe('endpoint coverage state', () => {
  it('is unknown when the agent reported no scopes', () => {
    expect(endpointCoverageState(undefined)).toBe('unknown');
    expect(endpointCoverageState([])).toBe('unknown');
  });

  it('is partial when any scope is incomplete', () => {
    expect(
      endpointCoverageState([
        { agent_product: 'claude-code', scope_key: 'home:/Users/a', kind: 'home', path: '/Users/a', complete: true, asset_count: 3, reason: '', observed_at: '' },
        { agent_product: 'claude-code', scope_key: 'project:/repo', kind: 'project', path: '/repo', complete: false, asset_count: 0, reason: '不可读来源：permission_denied /repo/AGENTS.md', observed_at: '' },
      ]),
    ).toBe('partial');
  });

  it('is complete when every scope is complete', () => {
    expect(
      endpointCoverageState([
        { agent_product: 'claude-code', scope_key: 'home:/Users/a', kind: 'home', path: '/Users/a', complete: true, asset_count: 0, reason: '', observed_at: '' },
      ]),
    ).toBe('complete');
  });
});
```

- [ ] **Step 2: 运行并确认失败**

Run: `cd frontend && npx vitest run src/components/AIInventory/model.test.ts`
Expected: FAIL，`endpointCoverageState is not a function`

- [ ] **Step 3: 实现派生函数**

```ts
export type EndpointCoverageState = 'complete' | 'partial' | 'unknown';

/**
 * Coverage of one endpoint's last scan. No scopes means the agent never
 * reported scan coverage — that is "unknown", never "complete".
 */
export function endpointCoverageState(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageState {
  if (!scopes || scopes.length === 0) return 'unknown';
  return scopes.some((scope) => !scope.complete) ? 'partial' : 'complete';
}
```

`CatalogEndpoint` 增加 `scopes?: DiscoveryScope[]`；`loadCatalog` 的响应类型增加 `discovery_scopes?: DiscoveryScope[]`，映射为 `scopes: inventory.discovery_scopes ?? []`（同一响应已有该字段，不新增请求）。

- [ ] **Step 4: 终端列表加列**

在 `pages/endpoints/index.tsx` 的列定义中、`AI Agent` 列之前插入：

```tsx
{
  title: '采集覆盖',
  width: 130,
  render: (_, r) => {
    const host = hosts.find((h) => h.endpoint.id === r.id);
    const state = endpointCoverageState(host?.scopes);
    if (state === 'unknown')
      return <Typography.Text type="secondary">未上报</Typography.Text>;
    if (state === 'partial')
      return <Typography.Text type="warning">部分</Typography.Text>;
    return <Typography.Text>完整</Typography.Text>;
  },
},
```

- [ ] **Step 5: 修正中性态文案**

`CoveragePill` 的 0 态改为“无缺口上报”，title 改为“没有上报覆盖缺口；不代表该范围的资产已确认完整”。这样与“未上报”区分开。

- [ ] **Step 6: 运行前端校验**

Run: `cd frontend && npx vitest run src/components/AIInventory && npx tsc --noEmit -p tsconfig.json && npx biome check src/components/AIInventory src/pages/endpoints`
Expected: 测试 PASS；tsc 无输出；biome 仅剩已知的既有告警

- [ ] **Step 7: 提交**

```bash
git add frontend/src/components/AIInventory/model.ts frontend/src/components/AIInventory/model.test.ts frontend/src/components/AIInventory/service.ts frontend/src/pages/endpoints/index.tsx frontend/src/components/AIInventory/index.tsx
git commit -m "feat(console): show discovery coverage on the endpoint list"
```

### Task 7: 端到端验收

- [ ] **Step 1: 跑 Go 全量检查**

Run: `go build ./agent/... && go vet ./agent/... && go test ./agent/...`
Expected: 通过；已知与本计划无关的历史失败（`test/integration` Cursor、`test/osmatrix`、Hermes e2e）不得新增。

- [ ] **Step 2: Windows 交叉编译**

Run: `GOOS=windows GOARCH=amd64 go build ./agent/...`
Expected: 通过

- [ ] **Step 3: 前端全量检查**

Run: `cd frontend && npx vitest run src/components/AIInventory src/pages/endpoints && npx tsc --noEmit -p tsconfig.json`
Expected: PASS

- [ ] **Step 4: 现场复测（VM）**

在测试 macOS VM 与 Windows VM 上安装新 Agent 并触发一次扫描，然后重跑审计脚本：
- 每条 `complete=false` 的 scope 至少有 1 条含路径的 `reason`；
- 终端列表显示“完整/部分/未上报”；
- Windows 上 codex/cursor/openclaw/hermes/kilocode 若已安装，必须出现安装资产与版本；未安装则不得再生成可疑的 0 资产产品行。

---

## Phase 2 / Phase 3 路线（另行出计划）

以下为审计确认的 P1/P2 项。它们涉及数据库迁移、proto 兼容或跨页口径调整，**不在本计划内执行**；Phase 1 合并后按下列顺序单独编写计划：

| 阶段 | 主题 | 交付物 | 验收标准 |
| --- | --- | --- | --- |
| Phase 2.1 | 台账生命周期 | `endpoint_asset_observations.removed_at` 迁移；`/api/v1/assets` 过滤 removed；资产保留与清理 job | 能回答“何时消失”；已卸载资产不再出现在终端资产列表 |
| Phase 2.2 | 资产身份 | Skill/插件改用内容哈希聚合，新增跨端点资产分布接口 | 同一 Skill 在不同用户名下合并为一条资产，显示 N 台终端 |
| Phase 2.3 | 摄入可靠性 | `scan_id`/`observed_at` 排序保护；单 item 失败隔离；上报 ACK | 过期快照不会复活/误删资产；坏 item 不再中断整份快照 |
| Phase 2.4 | MCP 工具完整性 | 主动 `tools/list` 或台账显式标注“被动观测” | UI 不再把“未观测”读成“不存在” |
| Phase 3 | 呈现一致性 | 统一资产/组件计数口径；Skill 游标分页；资产首末观测时间；未归属资产终端列 | 同一页面同一数字只有一种算法；列表不再静默截断 |

## 风险与约束

- **多用户默认扫描**会扩大读取范围，需在安装文档中说明；`filematch` 仍跳过 Shared/Guest/隐藏目录。
- **CLAUDE_CONFIG_DIR** 只对当前用户生效，跨用户安装的 Agent 不得用服务账户环境解析其他用户路径。
- **Windows 实机验证**只能在专用 VM 进行；本计划中的 Windows 路径逻辑用合成目录测试，实机结果单独记录。
- Phase 1 不改 proto/DB，因此不引入前后端版本兼容风险；Phase 2 的每项都需要独立迁移与回滚设计。
