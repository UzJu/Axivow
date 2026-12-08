# Axivow Sandbox Runtime Phase 1（执行底座）Implementation Plan

> **执行修订（2026-12）：** 产品最终决定默认 `runtime=runc`（普通 Docker 容器），Kata 为显式可选项；Task/Session/Persistent 均允许两种 runtime，不自动降级。下文历史步骤中“Kata 默认 / Task 固定 Kata / `runc_enabled=false`”等描述已被此修订覆盖，以代码与 `docs/operations/sandbox-runtime.md` 为准。

> **执行状态（2026-12-06）：** 代码、配置、API、前端与本地测试已完成；真实节点验收未执行。状态与偏差见 [Phase 1 状态](../../architecture/sandbox-runtime-phase-1-status.md)。本文件 checkbox 是设计步骤记录，不作为完成标记。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 删除旧 gVisor Runner 执行面，交付默认 runc、可选 Kata 的 Sandbox Manager、Sandbox Worker、Task Sandbox 生命周期与 runtime 校验；旧 Runner 不保留回退路径。

**Architecture:** 新增三个独立进程入口中的两个（Manager、Worker），复用现有 PostgreSQL、mTLS、评估 Harness 与 `sandbox_runs` 证据路径。Worker 在部署时已准备好的 Linux 节点上通过 Docker 创建容器：`kata` 需 KVM 节点，`runc` 可用普通 Linux ECS；Manager 负责生命周期、调度、心跳与对账。Skill 评估（Task）强制 Kata。旧 `axivow-sandbox-runner` 进程、HTTP Server、Client、gVisor 队列执行路径与 `sandbox.executor` 开关全部删除，不存在旧执行后端回退分支。

**Tech Stack:** Go 1.26.10、PostgreSQL/pgx/goose、Docker Engine 26+（Kata 官方支持路径）、Kata Containers、QEMU/KVM、mTLS（TLS 1.3）、React/Umi Max（Phase 1 起）。

**Spec:** [Sandbox Runtime 架构设计](../../architecture/sandbox-runtime-architecture.md)（前置：[现状审计](../../architecture/sandbox-runtime-audit.md)）

## 计划范围

本计划只覆盖设计文档的 **Phase 1（基础执行面）**：Manager/Worker、Task 模式、runtime 校验（Kata 默认，runc 基础设施）、删除旧 Runner、控制台只读 API，以及 **Sandbox 列表/详情前端页面（进度、执行日志、生命周期）**。Session/Persistent 的 runc 用户选择、文件 API、Egress Gateway、Skill 检测页的 Runtime 扩展与完整安全/性能验收分别见 Phase 2/3 计划；执行前先完成本计划的协议与数据契约。

**为什么拆分**：Phase 1 可独立交付并验证（能创建 Kata Task Sandbox、能跑一次评估、控制台可查看）；Phase 2/3 依赖 Phase 1 的 `sandbox` schema、Worker 协议与权限模型。把所有内容塞进一份计划会产生无法逐任务验收的超大文档。

## Global Constraints

- 工作目录固定为仓库根；**禁止 git worktree**。所有开发、测试、提交在当前目录完成。
- **执行前必须由仓库负责人处理现有未提交改动**。当前工作区有大量无关改动；本计划的每个提交步骤只允许 `git add` 明确列出的文件，**禁止 `git add -A` / `git commit -a`**。若无法隔离，暂停并交回负责人。
- 配置只用严格 YAML：`KnownFields(true)`、未知字段失败、禁止 `os.Getenv`/环境变量覆盖/dotenv/Compose `environment:` 注入。新增配置同步更新样例与文档。
- Sandbox 默认 `runtime=kata`；`runc` 只在请求显式指定且部署开关 `sandbox.runc_enabled=true` 时用于 Session/Persistent，Task/Skill 评估禁止 `runc`。任何路径都不得静默切换 runtime；请求的 runtime 不可用时直接 `failed`/`ErrNoCapacity`，不得回退到旧 Runner、gVisor 或另一种 runtime。
- API/Worker/Manager 不访问 Docker；只有 Sandbox Worker 使用 Docker CLI。评测容器不得挂载 `/var/run/docker.sock`、宿主目录、设备或特权。
- 所有新增 HTTP API 必须服务端鉴权：控制台 API 用会话/CSRF/RBAC；Manager/Worker 用 mTLS。前端参数不能映射为任意 Docker 参数。
- 敏感数据（命令、环境、URL、凭证）落库前脱敏；不记录 Skill 原文、模型凭证或完整命令输出。
- Go 代码 `gofmt`；常规验证 `go test ./...`、`go vet ./...`；DB 测试需要本地 `axivow_test` 库且会重建 schema，必须串行执行。
- 文档默认中文；协议字段、代码标识符保留英文。
- 没有 Linux KVM 节点时，Kata 实机验收项标记“未验证”，不得声称通过；runc 基础用例可在普通 Linux 节点执行，但不能替代 Kata 结论。
- **Sandbox Core 必须保持通用**：Manager/Worker/protocol 不依赖 Skill、AssessmentRun、findings 或 canary；这些只存在于 Backend 的 Skill 评估 adapter（`sandbox_tasks`/`sandbox_runs`/`worker.Harness`）与消费者视图中。

---

### Task 1: Sandbox Runtime 配置（Kata 默认，runc 受部署开关控制，无执行后端开关）

**Files:**
- Create: `backend/internal/config/sandbox_runtime.go`
- Test: `backend/internal/config/sandbox_runtime_test.go`
- Modify: `backend/internal/config/config.go`（`Config.Sandbox` 类型、路径解析、`validate` 调用）
- Modify: `backend/internal/config/assessment_auto.go:300-306`（`sandbox.enabled` 的依赖检查）
- Modify: `backend/internal/config/assessment_auto_test.go`
- Modify: `backend/internal/app/api.go`（编译适配：读取 `Sandbox.Manager`，旧客户端暂留到 Task 12）
- Modify: `backend/internal/app/assessment_auto.go`（修订号读取）
- Modify: `configs/backend.yaml`

**Interfaces:**
- Produces:
  - `config.SandboxRuntimeConfig`、`config.ManagerClientConfig`
  - `SandboxRuntimeConfig.EvalImageRef/EvalImageDigest`：评估镜像由 Backend 配置并随 `AssessmentTask` 下发，Manager/Worker 不各自猜测；digest 必须是 `sha256:<64 hex>`。
  - `func (c SandboxRuntimeConfig) Validate() error`
  - `func (c SandboxRuntimeConfig) EffectiveEvalRevision() string`（空值回退 `"1"`）
  - `func (c ManagerClientConfig) Timeout() time.Duration`（默认 7m）
- 不再存在 `sandbox.executor`、`legacy_runner` 或旧 Runner 的 `sandbox.url/ca_file/cert_file/key_file` 配置。

- [ ] **Step 1: 写失败测试**

`backend/internal/config/sandbox_runtime_test.go`：

```go
package config

import (
	"strings"
	"testing"
	"time"
)

func validManagerConfig() SandboxRuntimeConfig {
	return SandboxRuntimeConfig{
		Manager: ManagerClientConfig{
			URL:            "https://127.0.0.1:9445",
			CAFile:         "ca.pem",
			CertFile:       "client.pem",
			KeyFile:        "client-key.pem",
			TimeoutSeconds: 420,
		},
		EvalImageRef:    "registry.example/axivow/sandbox-eval",
		EvalImageDigest: "sha256:" + strings.Repeat("a", 64),
	}
}

func TestSandboxRuntimeConfigValidate(t *testing.T) {
	if err := validManagerConfig().Validate(); err != nil {
		t.Fatalf("有效配置被拒绝: %v", err)
	}
	if err := (SandboxRuntimeConfig{}).Validate(); err == nil || !strings.Contains(err.Error(), "sandbox.manager.url") {
		t.Fatalf("空配置必须因缺少 Manager URL 失败，实际 %v", err)
	}
	cases := []struct {
		name string
		cfg  SandboxRuntimeConfig
		want string
	}{
		{"manager missing url", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.URL = ""
			return c
		}(), "sandbox.manager.url"},
		{"manager http url", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.URL = "http://127.0.0.1:9445"
			return c
		}(), "https"},
		{"manager missing cert", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.CertFile = ""
			return c
		}(), "cert_file"},
		{"manager bad timeout", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.TimeoutSeconds = 5
			return c
		}(), "timeout_seconds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误应包含 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestManagerClientConfigTimeoutDefault(t *testing.T) {
	if got := (ManagerClientConfig{}).Timeout(); got != 7*time.Minute {
		t.Fatalf("默认超时应为 7m，实际 %s", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./backend/internal/config -run 'TestSandboxRuntimeConfigValidate|TestManagerClientConfigTimeoutDefault' -v`
Expected: FAIL（`SandboxRuntimeConfig` 未定义）

- [ ] **Step 3: 实现配置类型**

`backend/internal/config/sandbox_runtime.go`：

```go
package config

import (
	"fmt"
	"net/url"
	"time"
)

// ManagerClientConfig 是 Backend → Sandbox Manager 的内部 mTLS 客户端配置。
type ManagerClientConfig struct {
	URL            string `yaml:"url"`
	CAFile         string `yaml:"ca_file"`
	CertFile       string `yaml:"cert_file"`
	KeyFile        string `yaml:"key_file"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

func (c ManagerClientConfig) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return 7 * time.Minute
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

func (c SandboxRuntimeConfig) EffectiveEvalRevision() string {
	if c.EvalRevision == "" {
		return "1"
	}
	return c.EvalRevision
}

// SandboxRuntimeConfig 只有 Manager 一个执行后端；EvalRevision 是 Backend 消费者修订号，
// Manager/Worker 不读取；Skill adapter 用它参与 PolicyRevision。
// RuncEnabled 控制用户是否可为 Session/Persistent 选择普通 Docker 容器；默认 false。
type SandboxRuntimeConfig struct {
	Manager         ManagerClientConfig `yaml:"manager"`
	EvalRevision    string              `yaml:"eval_revision"`
	EvalImageRef    string              `yaml:"eval_image_ref"`
	EvalImageDigest string              `yaml:"eval_image_digest"`
	RuncEnabled     bool                `yaml:"runc_enabled"`
}

func (c SandboxRuntimeConfig) Validate() error {
	if c.Manager.URL == "" {
		return fmt.Errorf("sandbox.manager.url 必填")
	}
	if c.EvalImageRef == "" || strings.Contains(c.EvalImageRef, ":latest") {
		return fmt.Errorf("sandbox.eval_image_ref 必填且禁止 latest")
	}
	if !strings.HasPrefix(c.EvalImageDigest, "sha256:") || len(c.EvalImageDigest) != 71 {
		return fmt.Errorf("sandbox.eval_image_digest 必须是 sha256:<64 hex>")
	}
	u, err := url.Parse(c.Manager.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("sandbox.manager.url 必须是无用户信息、无查询与片段的 https 地址")
	}
	if c.Manager.CAFile == "" || c.Manager.CertFile == "" || c.Manager.KeyFile == "" {
		return fmt.Errorf("sandbox.manager 必须配置 ca_file、cert_file 与 key_file")
	}
	if c.Manager.TimeoutSeconds != 0 && (c.Manager.TimeoutSeconds < 30 || c.Manager.TimeoutSeconds > 3600) {
		return fmt.Errorf("sandbox.manager.timeout_seconds 必须在 30 到 3600 之间")
	}
	return nil
}
```

在 `config.go` 中：

```go
Sandbox SandboxRuntimeConfig `yaml:"sandbox"`
```

路径解析处（`config.go:522-525`）追加 Manager 路径解析：

```go
if cfg.Sandbox.Manager.URL != "" {
	base := filepath.Dir(path)
	cfg.Sandbox.Manager.CAFile = resolvePath(base, cfg.Sandbox.Manager.CAFile)
	cfg.Sandbox.Manager.CertFile = resolvePath(base, cfg.Sandbox.Manager.CertFile)
	cfg.Sandbox.Manager.KeyFile = resolvePath(base, cfg.Sandbox.Manager.KeyFile)
}
```

`validateAssessmentAuto` 中调用；未启用沙箱时不要求 Manager 配置：

```go
if sandbox.Enabled {
	if err := c.Sandbox.Validate(); err != nil {
		return fmt.Errorf("assessment_auto.sandbox.enabled=true 时 sandbox 配置无效: %w", err)
	}
}
```

删除原有 `if sandbox.Enabled && c.Sandbox.URL == ""` 检查；缺 URL 已由 `SandboxRuntimeConfig.Validate` 报 `sandbox.manager.url`。`eval_revision` 校验保留。`config.go` 不再使用 `sandbox.ClientConfig`，移除对应 import。

- [ ] **Step 4: 更新样例与既有测试**

`configs/backend.yaml` 的 sandbox 段替换为：

```yaml
sandbox:
  eval_revision: "1"
  eval_image_ref: "registry.example/axivow/sandbox-eval"
  eval_image_digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"
  runc_enabled: false
  manager:
    url: "https://127.0.0.1:9445"
    ca_file: "secrets/sandbox-ca.pem"
    cert_file: "secrets/sandbox-client.pem"
    key_file: "secrets/sandbox-client-key.pem"
    timeout_seconds: 420
```

`runc_enabled` 默认 `false`：控制台与 API 拒绝 `runtime=runc`；设为 `true` 只放开 Session/Persistent，Skill 评估 Task 仍固定 Kata。

样例中的全零 digest 只是格式占位，部署前必须替换为实际镜像 digest；启动校验拒绝 `latest`，验收脚本也拒绝全零占位。

旧 `sandbox.url`、`ca_file`、`cert_file`、`key_file` 与 `executor` 字段不再出现在 `configs/backend.yaml` 或 `config.SandboxRuntimeConfig` 中；`sandbox.ClientConfig` 保持到 Task 12 随旧客户端一起删除。`assessment_auto_test` 改为断言缺少 `sandbox.manager.url` 的失败信息。

- [ ] **Step 4b: 编译适配（为 Task 12 留出过渡）**

- `backend/internal/app/assessment_auto.go:57` 与 `backend/internal/app/api.go:474` 改为调用 `cfg.Sandbox.EffectiveEvalRevision()`。
- `backend/internal/app/api.go:433` 与 `:854` 的 `cfg.Sandbox.URL` 改为 `cfg.Sandbox.Manager.URL`。
- `backend/internal/app/api.go:855` 暂时改为：
  ```go
  client, err := sandbox.NewClient(sandbox.ClientConfig{
      URL: cfg.Sandbox.Manager.URL, CAFile: cfg.Sandbox.Manager.CAFile,
      CertFile: cfg.Sandbox.Manager.CertFile, KeyFile: cfg.Sandbox.Manager.KeyFile,
  })
  ```
  这段只保证 Task 12 之前可编译；Task 12 会用 `ManagerClient` 替换并删除 `sandbox.NewClient`。
- `backend/internal/config/assessment_auto.go:303` 的 `c.Sandbox.URL` 改为 `c.Sandbox.Manager.URL`。
- `backend/internal/config/assessment_auto_test.go`：把 `cfg.Sandbox.URL = "https://..."` 改为 `cfg.Sandbox = validManagerConfig()`；空配置用例断言错误包含 `sandbox.manager.url`，并把测试名从 `RequiresRunnerURL` 改为 `RequiresManagerURL`。

- [ ] **Step 5: 运行测试与编译**

Run: `go test ./backend/internal/config -v`
Run: `go build ./backend/internal/app ./backend/internal/config`
Expected: PASS

- [ ] **Step 6: 提交（仅这些文件）**

```bash
git add backend/internal/config/sandbox_runtime.go backend/internal/config/sandbox_runtime_test.go backend/internal/config/config.go backend/internal/config/assessment_auto.go backend/internal/config/assessment_auto_test.go backend/internal/app/api.go backend/internal/app/assessment_auto.go configs/backend.yaml
git commit -m "feat(sandbox): replace legacy runner config with manager-only config"
```

---

### Task 2: Manager/Worker 共享协议类型与校验

**Files:**
- Create: `backend/internal/sandbox/protocol/types.go`
- Create: `backend/internal/sandbox/protocol/validate.go`
- Test: `backend/internal/sandbox/protocol/validate_test.go`

**Interfaces:**
- Produces（后续任务全部依赖这些名称）：
  - `protocol.SandboxType`（`SandboxTask/SandboxSession/SandboxPersistent`）
  - `protocol.SandboxState`（`StateRequested/StateScheduled/StateCreating/StateRunning/StateCompleted/StateFailed/StateTimedOut/StateCancelled/StateDestroying/StateDestroyed/StateDegraded`）
  - `protocol.ResourceSpec`、`protocol.Owner`、`protocol.CreateSandboxRequest`（含 `Runtime` 与 `EffectiveRuntime()`）、`protocol.Sandbox`
  - `protocol.ExecRequest`、`protocol.ExecResult`、`protocol.AssessmentTask`
  - `protocol.RuntimeInfo`、`protocol.WorkerStatus`、`protocol.WorkerCreateResult`
  - `protocol.ValidateCreate(SandboxType, CreateSandboxRequest) error`、`protocol.ValidateExec(ExecRequest) error`
  - `protocol.ValidateRuntime(t SandboxType, runtime string) error`：空值按 `kata`；`runc` 只允许 `session/persistent`，`task` 固定 `kata`；其他值拒绝。
- 通用 Sandbox 核心只用 `CreateSandboxRequest`/`ExecRequest`/`ExecResult`/`Sandbox`；`protocol.AssessmentTask` 与 `sandbox.Observation` 是 Skill 评估 adapter 的 payload，不作为通用字段或必填条件。

- [ ] **Step 1: 写失败测试**

`validate_test.go`：

```go
package protocol

import (
	"strings"
	"testing"
)

func validCreate() CreateSandboxRequest {
	return CreateSandboxRequest{
		OrganizationID: "org-1",
		Type:           SandboxTask,
		ImageRef:       "registry.example/axivow/sandbox-eval",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		TTLSeconds:     900,
	}
}

func TestValidateCreate(t *testing.T) {
	if err := ValidateCreate(validCreate()); err != nil {
		t.Fatalf("有效请求被拒绝: %v", err)
	}
	cases := []struct{ name string; mutate func(*CreateSandboxRequest); want string }{
		{"missing org", func(r *CreateSandboxRequest) { r.OrganizationID = "" }, "organization_id"},
		{"bad type", func(r *CreateSandboxRequest) { r.Type = "pod" }, "type"},
		{"bad digest", func(r *CreateSandboxRequest) { r.ImageDigest = "sha256:short" }, "image_digest"},
		{"bad image ref", func(r *CreateSandboxRequest) { r.ImageRef = "registry/x:latest" }, "image_ref"},
		{"cpu over limit", func(r *CreateSandboxRequest) { r.Resources.CPUMilli = 32001 }, "cpu_milli"},
		{"ttl over limit", func(r *CreateSandboxRequest) { r.TTLSeconds = 86401 }, "ttl_seconds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := validCreate()
			tc.mutate(&req)
			if err := ValidateCreate(req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误应包含 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestValidateRuntimeSelection(t *testing.T) {
	task := validCreate()
	task.Runtime = "runc"
	if err := ValidateCreate(task); err == nil || !strings.Contains(err.Error(), "runc") {
		t.Fatalf("task 必须拒绝 runc，实际 %v", err)
	}
	session := validCreate()
	session.Type = SandboxSession
	session.Owner.SessionID = "ses-1"
	if got := session.EffectiveRuntime(); got != "kata" {
		t.Fatalf("空 runtime 默认应为 kata，实际 %q", got)
	}
	session.Runtime = "runc"
	if err := ValidateCreate(session); err != nil {
		t.Fatalf("session 应允许 runc: %v", err)
	}
	session.Runtime = "gvisor"
	if err := ValidateCreate(session); err == nil {
		t.Fatal("未知 runtime 必须拒绝")
	}
}

func TestValidateExec(t *testing.T) {
	ok := ExecRequest{Argv: []string{"sh", "-lc", "echo ok"}, TimeoutSeconds: 60}
	if err := ValidateExec(ok); err != nil {
		t.Fatalf("有效 Exec 被拒绝: %v", err)
	}
	for _, req := range []ExecRequest{
		{Argv: nil},
		{Argv: []string{""}},
		{Argv: []string{"sh"}, TimeoutSeconds: 3601},
		{Argv: []string{"sh"}, Cwd: "/etc"},
	} {
		if err := ValidateExec(req); err == nil {
			t.Fatalf("非法 Exec 未被拒绝: %+v", req)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/protocol -v`
Expected: FAIL（包不存在）

- [ ] **Step 3: 实现协议类型**

`types.go`：定义以下完整结构（字段名即 JSON 契约，禁止后续改名）：

```go
package protocol

import "time"

type SandboxType string

const (
	SandboxTask       SandboxType = "task"
	SandboxSession    SandboxType = "session"
	SandboxPersistent SandboxType = "persistent"
)

type SandboxState string

const (
	StateRequested  SandboxState = "requested"
	StateScheduled  SandboxState = "scheduled"
	StateCreating   SandboxState = "creating"
	StateRunning    SandboxState = "running"
	StateCompleted  SandboxState = "completed"
	StateFailed     SandboxState = "failed"
	StateTimedOut   SandboxState = "timed_out"
	StateCancelled  SandboxState = "cancelled"
	StateDestroying SandboxState = "destroying"
	StateDestroyed  SandboxState = "destroyed"
	StateDegraded   SandboxState = "degraded"
)

type ResourceSpec struct {
	Profile        string `json:"profile"`
	CPUMilli       int64  `json:"cpu_milli"`
	MemoryMB       int64  `json:"memory_mb"`
	PIDs           int    `json:"pids"`
	DiskMB         int64  `json:"disk_mb"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type Owner struct {
	UserID    string `json:"user_id"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
}

type CreateSandboxRequest struct {
	OrganizationID string            `json:"organization_id"`
	Type           SandboxType       `json:"type"`
	Runtime        string            `json:"runtime,omitempty"` // kata（默认）| runc；task 只允许 kata
	ImageRef       string            `json:"image_ref"`
	ImageDigest    string            `json:"image_digest"`
	Resources      ResourceSpec      `json:"resources"`
	NetworkPolicy  string            `json:"network_policy_id"`
	TTLSeconds     int               `json:"ttl_seconds"`
	Owner          Owner             `json:"owner"`
	Labels         map[string]string `json:"labels,omitempty"`
}

func (r CreateSandboxRequest) EffectiveRuntime() string {
	if r.Runtime == "" {
		return "kata"
	}
	return r.Runtime
}

type Sandbox struct {
	ID             string            `json:"id"`
	OrganizationID string            `json:"organization_id"`
	Type           SandboxType       `json:"type"`
	State          SandboxState      `json:"state"`
	Runtime        string            `json:"runtime"`
	WorkerID       string            `json:"worker_id"`
	ImageRef       string            `json:"image_ref"`
	ImageDigest    string            `json:"image_digest"`
	GuestKernel    string            `json:"guest_kernel"`
	FailureReason  string            `json:"failure_reason"`
	Resources      ResourceSpec      `json:"resources"`
	Labels         map[string]string `json:"labels,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	ExpiresAt      *time.Time        `json:"expires_at,omitempty"`
	StoppedAt      *time.Time        `json:"stopped_at,omitempty"`
}

type ExecRequest struct {
	Argv           []string `json:"argv"`
	Cwd            string   `json:"cwd"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type ExecResult struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	DurationMS int64  `json:"duration_ms"`
}

// Execution 是控制台展示的命令/评估记录；输出为脱敏后的有界摘要。
type Execution struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	SandboxID      string     `json:"sandbox_id"`
	ArgvSummary    string     `json:"argv_summary"`
	ExitCode       int        `json:"exit_code"`
	StdoutSummary  string     `json:"stdout_summary"`
	StderrSummary  string     `json:"stderr_summary"`
	Truncated      bool       `json:"truncated"`
	StartedAt      time.Time  `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

type AssessmentTask struct {
	OrganizationID string `json:"organization_id"`
	TaskID         string `json:"task_id"`
	Attempt        int    `json:"attempt"` // 任务尝试序号，参与 Manager 幂等键；每次重试是独立执行
	ContentHash    string `json:"content_hash"`
	Archive        []byte `json:"archive"`
	ImageRef       string `json:"image_ref"`
	ImageDigest    string `json:"image_digest"`
}

type RuntimeInfo struct {
	Name           string `json:"name"`
	KataVersion    string `json:"kata_version"`
	GuestKernel    string `json:"guest_kernel"`
	DockerVersion  string `json:"docker_version"`
	QEMUVersion    string `json:"qemu_version"`
	KVM            bool   `json:"kvm"`
	NestedVirt     bool   `json:"nested_virt"`
	Seccomp        string `json:"seccomp"`
	AppArmor       string `json:"apparmor"`
	Reason         string `json:"reason,omitempty"`
}

type WorkerStatus struct {
	ID              string                    `json:"id"`
	NodeName        string                    `json:"node_name"`
	Address         string                    `json:"address"`
	State           string                    `json:"state"` // ready|unavailable|offline
	Runtime         RuntimeInfo               `json:"runtime"`            // 主 runtime：kata 优先；仅 runc 时为 runc
	Runtimes        map[string]RuntimeInfo    `json:"runtimes,omitempty"` // 本节点已验证的 runtime → 信息
	Capabilities    []string                  `json:"capabilities,omitempty"` // task|session|persistent|egress|kata|runc
	MaxSandboxes    int                       `json:"max_sandboxes"`
	ActiveSandboxes int         `json:"active_sandboxes"`
	LastHeartbeat   time.Time   `json:"last_heartbeat_at"`
}

type WorkerCreateResult struct {
	ContainerID string      `json:"container_id"`
	Runtime     RuntimeInfo `json:"runtime"`
}

type ResourceUsage struct {
	CPUMilli int64 `json:"cpu_milli"`
	MemoryMB int64 `json:"memory_mb"`
	PIDs     int   `json:"pids"`
	DiskMB   int64 `json:"disk_mb"`
}

// 以下三个类型同时被 Manager、PostgreSQL 存储与控制台 API 使用；
// 放在 protocol 包避免跨包同名结构无法满足同一接口。
type SandboxFilter struct {
	Type   SandboxType  `json:"type,omitempty"`
	State  SandboxState `json:"state,omitempty"`
	Worker string       `json:"worker,omitempty"`
	Cursor time.Time    `json:"cursor,omitempty"`
	Limit  int          `json:"limit,omitempty"`
}

type TransitionFields struct {
	WorkerID       string     `json:"worker_id,omitempty"`
	FailureReason  string     `json:"failure_reason,omitempty"`
	GuestKernel    string     `json:"guest_kernel,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	StoppedAt      *time.Time `json:"stopped_at,omitempty"`
	LastActivityAt *time.Time `json:"last_activity_at,omitempty"`
}

type LifecycleEvent struct {
	OrganizationID string         `json:"organization_id"`
	SandboxID      string         `json:"sandbox_id"`
	Event          string         `json:"event"`
	Actor          string         `json:"actor"`
	Reason         string         `json:"reason"`
	Detail         map[string]any `json:"detail,omitempty"`
}
```

`validate.go` 实现：

```go
package protocol

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

func ValidateCreate(req CreateSandboxRequest) error {
	if req.OrganizationID == "" {
		return errors.New("organization_id 必填")
	}
	switch req.Type {
	case SandboxTask, SandboxSession, SandboxPersistent:
	default:
		return fmt.Errorf("type 必须是 task/session/persistent，实际 %q", req.Type)
	}
	if err := ValidateRuntime(req.Type, req.Runtime); err != nil {
		return err
	}
	if req.ImageRef == "" || strings.Contains(req.ImageRef, ":latest") {
		return errors.New("image_ref 必填且禁止 latest")
	}
	if !strings.HasPrefix(req.ImageDigest, "sha256:") || len(req.ImageDigest) != 71 {
		return errors.New("image_digest 必须是 sha256:<64 hex>")
	}
	if req.Resources.CPUMilli < 100 || req.Resources.CPUMilli > 32000 {
		return errors.New("cpu_milli 必须在 100 到 32000 之间")
	}
	if req.Resources.MemoryMB < 128 || req.Resources.MemoryMB > 32768 {
		return errors.New("memory_mb 必须在 128 到 32768 之间")
	}
	if req.Resources.PIDs < 16 || req.Resources.PIDs > 4096 {
		return errors.New("pids 必须在 16 到 4096 之间")
	}
	if req.Resources.TimeoutSeconds < 10 || req.Resources.TimeoutSeconds > 3600 {
		return errors.New("timeout_seconds 必须在 10 到 3600 之间")
	}
	if req.TTLSeconds < 0 || req.TTLSeconds > 86400 {
		return errors.New("ttl_seconds 必须在 0 到 86400 之间")
	}
	if req.Type == SandboxPersistent && req.TTLSeconds != 0 {
		return errors.New("persistent 不接受 ttl_seconds")
	}
	if len(req.Labels) > 20 {
		return errors.New("labels 最多 20 个")
	}
	for k, v := range req.Labels {
		if k == "" || len(k) > 64 || len(v) > 256 {
			return fmt.Errorf("label %q 的 key 必须为 1–64 字符、value 不超过 256 字符", k)
		}
	}
	return nil
}

func ValidateRuntime(t SandboxType, runtime string) error {
	if runtime == "" {
		return nil
	}
	switch runtime {
	case "kata":
		return nil
	case "runc":
		if t != SandboxSession && t != SandboxPersistent {
			return errors.New("runc 只允许 session/persistent；task 评估必须 kata")
		}
		return nil
	default:
		return fmt.Errorf("runtime 必须是 kata 或 runc，实际 %q", runtime)
	}
}

func ValidateExec(req ExecRequest) error {
	if len(req.Argv) == 0 || len(req.Argv) > 64 {
		return errors.New("argv 必须包含 1 到 64 个元素")
	}
	for _, a := range req.Argv {
		if a == "" || len(a) > 4096 {
			return errors.New("argv 元素不得为空且长度不得超过 4096")
		}
	}
	if req.TimeoutSeconds < 1 || req.TimeoutSeconds > 3600 {
		return errors.New("timeout_seconds 必须在 1 到 3600 之间")
	}
	if req.Cwd != "" {
		clean := path.Clean(req.Cwd)
		if !strings.HasPrefix(clean, "/workspace") {
			return errors.New("cwd 只允许位于 /workspace 下")
		}
	}
	return nil
}
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/protocol -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/protocol
git commit -m "feat(sandbox): add manager worker protocol types and validation"
```

---

### Task 3: `sandbox` schema、权限与角色

**Files:**
- Create: `backend/migrations/00123_sandbox_runtime.sql`
- Create: `backend/internal/storage/postgres/sandbox_runtime_migration_test.go`
- Modify: `backend/internal/identity/rbac.go`（权限常量、`allPermissions`、内置角色）

**Interfaces:**
- Produces 权限码：`sandboxes:read`、`sandboxes:manage`、`sandboxes:exec`、`sandbox_workers:read`
- Produces 表：`sandbox.sandboxes`、`sandbox.sandbox_workers`、`sandbox.sandbox_executions`、`sandbox.sandbox_lifecycle_events`

- [ ] **Step 1: 写迁移测试**

```go
package postgres

import (
	"context"
	"database/sql"
	"testing"
)

func TestSandboxRuntimeSchema(t *testing.T) {
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Skipf("跳过：无测试数据库: %v", err)
	}
	defer db.Close()
	if err := Migrate(testConfig(), "../../../migrations"); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	ctx := context.Background()
	for _, table := range []string{
		"sandbox.sandboxes",
		"sandbox.sandbox_workers",
		"sandbox.sandbox_executions",
		"sandbox.sandbox_lifecycle_events",
	} {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("表 %s 未创建", table)
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM permissions WHERE code LIKE 'sandboxes:%' OR code='sandbox_workers:read'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("权限数量应为 4，实际 %d", n)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxRuntimeSchema -v`
Expected: FAIL（迁移/表不存在）

- [ ] **Step 3: 写迁移**

`00123_sandbox_runtime.sql`：

```sql
-- +goose Up
-- +goose StatementBegin
CREATE SCHEMA IF NOT EXISTS sandbox;

CREATE TABLE sandbox.sandboxes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    type text NOT NULL CHECK (type IN ('task','session','persistent')),
    state text NOT NULL CHECK (state IN (
        'requested','scheduled','creating','running','completed','failed',
        'timed_out','cancelled','destroying','destroyed','degraded')),
    runtime text NOT NULL DEFAULT 'kata' CHECK (runtime IN ('kata','runc') AND (type <> 'task' OR runtime = 'kata')),
    worker_id text NOT NULL DEFAULT '',
    image_ref text NOT NULL,
    image_digest text NOT NULL,
    resource_profile text NOT NULL DEFAULT 'small',
    cpu_milli bigint NOT NULL,
    memory_mb bigint NOT NULL,
    pids_limit integer NOT NULL,
    disk_mb bigint NOT NULL DEFAULT 0,
    timeout_seconds integer NOT NULL,
    network_policy_id text NOT NULL DEFAULT '',
    owner_user_id text NOT NULL DEFAULT '',
    owner_agent_id text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    labels jsonb NOT NULL DEFAULT '{}',
    idempotency_key text NOT NULL,
    failure_reason text NOT NULL DEFAULT '',
    guest_kernel text NOT NULL DEFAULT '',
    policy_revision text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    expires_at timestamptz,
    last_activity_at timestamptz,
    stopped_at timestamptz,
    UNIQUE (organization_id, idempotency_key)
);
CREATE INDEX sandboxes_org_state_idx ON sandbox.sandboxes (organization_id, state, created_at DESC);
CREATE INDEX sandboxes_worker_idx ON sandbox.sandboxes (worker_id, state);
CREATE INDEX sandboxes_expiry_idx ON sandbox.sandboxes (state, expires_at);
CREATE INDEX sandboxes_labels_idx ON sandbox.sandboxes USING gin (labels);

CREATE TABLE sandbox.sandbox_workers (
    id text PRIMARY KEY,
    node_name text NOT NULL,
    address text NOT NULL,
    cert_fingerprint text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'unknown',
    runtime text NOT NULL DEFAULT '',
    runtimes jsonb NOT NULL DEFAULT '{}',
    kata_version text NOT NULL DEFAULT '',
    guest_kernel text NOT NULL DEFAULT '',
    docker_version text NOT NULL DEFAULT '',
    qemu_version text NOT NULL DEFAULT '',
    kvm boolean NOT NULL DEFAULT false,
    nested_virt boolean NOT NULL DEFAULT false,
    capabilities jsonb NOT NULL DEFAULT '[]',
    max_sandboxes integer NOT NULL DEFAULT 0,
    active_sandboxes integer NOT NULL DEFAULT 0,
    last_heartbeat_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sandbox.sandbox_executions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL REFERENCES sandbox.sandboxes(id) ON DELETE CASCADE,
    argv_summary text NOT NULL DEFAULT '',
    exit_code integer NOT NULL DEFAULT 0,
    stdout_summary text NOT NULL DEFAULT '',
    stderr_summary text NOT NULL DEFAULT '',
    truncated boolean NOT NULL DEFAULT false,
    resource_usage jsonb NOT NULL DEFAULT '{}',
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz
);
CREATE INDEX sandbox_executions_sandbox_idx
    ON sandbox.sandbox_executions (sandbox_id, started_at DESC);

CREATE TABLE sandbox.sandbox_lifecycle_events (
    id bigserial PRIMARY KEY,
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL,
    event text NOT NULL,
    actor text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    detail jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_lifecycle_sandbox_idx
    ON sandbox.sandbox_lifecycle_events (sandbox_id, created_at);

INSERT INTO permissions (code) VALUES
    ('sandboxes:read'), ('sandboxes:manage'), ('sandboxes:exec'), ('sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin'
  AND p.code IN ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_admin'
  AND p.code IN ('sandboxes:read','sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_analyst' AND p.code = 'sandboxes:read'
ON CONFLICT DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM role_permissions WHERE permission_id IN
    (SELECT id FROM permissions WHERE code IN
        ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read'));
DELETE FROM permissions WHERE code IN
    ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read');
DROP SCHEMA IF EXISTS sandbox CASCADE;
-- +goose StatementEnd
```

- [ ] **Step 4: 注册权限常量**

`backend/internal/identity/rbac.go`：

```go
PermSandboxesRead        = "sandboxes:read"
PermSandboxesManage      = "sandboxes:manage"
PermSandboxesExec        = "sandboxes:exec"
PermSandboxWorkersRead   = "sandbox_workers:read"
```

加入 `allPermissions`；`platform_admin` 已自动持有全量权限。其余角色在 `rbac.go` 的 `BuiltinRoles` 声明之后追加：

```go
func init() {
	BuiltinRoles[RoleSecurityAdmin] = append(BuiltinRoles[RoleSecurityAdmin],
		PermSandboxesRead, PermSandboxWorkersRead)
	BuiltinRoles[RoleSecurityAnalyst] = append(BuiltinRoles[RoleSecurityAnalyst],
		PermSandboxesRead)
}
```

（`endpoint_admin`、`viewer` 不授予 Sandbox 权限。）检查 `bootstrap.go` 的权限同步逻辑能识别新码。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxRuntimeSchema -v`
Run: `go test ./backend/internal/identity -v`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add backend/migrations/00123_sandbox_runtime.sql backend/internal/storage/postgres/sandbox_runtime_migration_test.go backend/internal/identity/rbac.go
git commit -m "feat(sandbox): add sandbox schema, permissions and worker tables"
```

---

### Task 4: PostgreSQL 存储实现

**Files:**
- Create: `backend/internal/storage/postgres/sandbox_runtime.go`
- Test: `backend/internal/storage/postgres/sandbox_runtime_test.go`

**Interfaces:**
- Produces（Manager `Store` 接口的结构化实现）：
  - `postgres.SandboxFilter`
  - `postgres.TransitionFields`
  - `(*Store).CreateSandbox(ctx, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error)`
  - `(*Store).GetSandbox(ctx, orgID, id string) (protocol.Sandbox, error)`
  - `(*Store).ListSandboxes(ctx, orgID string, f SandboxFilter) ([]protocol.Sandbox, error)`
  - `(*Store).TransitionSandbox(ctx, orgID, id string, from []protocol.SandboxState, to protocol.SandboxState, f TransitionFields) (bool, error)`
  - `(*Store).UpsertWorker(ctx, w protocol.WorkerStatus) error`
  - `(*Store).ListWorkers(ctx) ([]protocol.WorkerStatus, error)`
  - `(*Store).AppendLifecycleEvent(ctx, ev LifecycleEvent) error`
  - `(*Store).ReapExpired(ctx, now time.Time) ([]protocol.Sandbox, error)`
  - `(*Store).CreateExecution(ctx, protocol.Execution) (string, error)`
  - `(*Store).FinishExecution(ctx, orgID, id string, exitCode int, stdout, stderr string, truncated bool, endedAt time.Time) error`
  - `(*Store).ListExecutions(ctx, orgID, sandboxID string, limit int) ([]protocol.Execution, error)`
  - `(*Store).ListLifecycleEvents(ctx, orgID, sandboxID string, limit int) ([]protocol.LifecycleEvent, error)`

- [ ] **Step 1: 写失败测试**

```go
package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestSandboxTransitionCAS(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-0000-0000-000000000001"
	// 该测试假定迁移已由 newTestStore 应用；若无 organizations 行则跳过。
	var exists bool
	if err := store.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM organizations WHERE id=$1)", org).Scan(&exists); err != nil || !exists {
		t.Skip("测试组织不存在")
	}
	req := protocol.CreateSandboxRequest{
		OrganizationID: org, Type: protocol.SandboxTask,
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		TTLSeconds: 900,
	}
	sb, err := store.CreateSandbox(ctx, req, "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := store.TransitionSandbox(ctx, org, sb.ID, []protocol.SandboxState{protocol.StateRequested}, protocol.StateRunning, TransitionFields{WorkerID: "worker-1", GuestKernel: "6.1.0"})
	if err != nil || !ok {
		t.Fatalf("首次迁移应成功: ok=%v err=%v", ok, err)
	}
	ok, err = store.TransitionSandbox(ctx, org, sb.ID, []protocol.SandboxState{protocol.StateRequested}, protocol.StateFailed, TransitionFields{FailureReason: "stale"})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("CAS 应拒绝重复迁移")
	}
	again, err := store.CreateSandbox(ctx, req, "idem-1")
	if err != nil || again.ID != sb.ID {
		t.Fatalf("幂等键应返回同一 Sandbox: %v %v", again.ID, err)
	}
}
```

（测试文件顶部补 `strings` import。）

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxTransitionCAS -v`
Expected: FAIL（方法未定义）

- [ ] **Step 3: 实现存储方法**

`sandbox_runtime.go` 关键实现：

```go
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type SandboxFilter = protocol.SandboxFilter

type TransitionFields = protocol.TransitionFields

type LifecycleEvent = protocol.LifecycleEvent

func (s *Store) CreateSandbox(ctx context.Context, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error) {
	labels, err := json.Marshal(req.Labels)
	if err != nil {
		return protocol.Sandbox{}, fmt.Errorf("labels: %w", err)
	}
	const q = `
INSERT INTO sandbox.sandboxes (
    organization_id, type, state, runtime, image_ref, image_digest,
    resource_profile, cpu_milli, memory_mb, pids_limit, disk_mb, timeout_seconds,
    network_policy_id, owner_user_id, owner_agent_id, session_id, labels,
    idempotency_key, expires_at
) VALUES ($1,$2,'requested',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,$17,now()+make_interval(secs=>$18))
ON CONFLICT (organization_id, idempotency_key) DO UPDATE SET updated_at = sandbox.sandboxes.updated_at
RETURNING id, organization_id, type, state, runtime, worker_id, image_ref, image_digest,
          guest_kernel, failure_reason, resource_profile, cpu_milli, memory_mb,
          pids_limit, disk_mb, timeout_seconds, labels,
          created_at, started_at, expires_at, stopped_at`
	row := s.pool.QueryRow(ctx, q, req.OrganizationID, req.Type, req.EffectiveRuntime(), req.ImageRef, req.ImageDigest,
		req.Resources.Profile, req.Resources.CPUMilli, req.Resources.MemoryMB, req.Resources.PIDs,
		req.Resources.DiskMB, req.Resources.TimeoutSeconds, req.NetworkPolicy, req.Owner.UserID,
		req.Owner.AgentID, req.Owner.SessionID, labels, idempotencyKey, req.TTLSeconds)
	return scanSandbox(row)
}

func (s *Store) TransitionSandbox(ctx context.Context, orgID, id string, from []protocol.SandboxState, to protocol.SandboxState, f TransitionFields) (bool, error) {
	const q = `
UPDATE sandbox.sandboxes SET
    state = $4,
    worker_id = CASE WHEN $5 <> '' THEN $5 ELSE worker_id END,
    failure_reason = CASE WHEN $6 <> '' THEN $6 ELSE failure_reason END,
    guest_kernel = CASE WHEN $7 <> '' THEN $7 ELSE guest_kernel END,
    started_at = COALESCE($8, started_at),
    expires_at = COALESCE($9, expires_at),
    stopped_at = COALESCE($10, stopped_at),
    last_activity_at = COALESCE($11, last_activity_at),
    updated_at = now()
WHERE organization_id = $1 AND id = $2 AND state = ANY($3)
RETURNING id`
	var out string
	err := s.pool.QueryRow(ctx, q, orgID, id, from, to, f.WorkerID, f.FailureReason,
		f.GuestKernel, f.StartedAt, f.ExpiresAt, f.StoppedAt, f.LastActivityAt).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
```

其余方法按固定 SQL 实现：

| 方法 | SQL 契约 |
| --- | --- |
| `GetSandbox` | `SELECT ... FROM sandbox.sandboxes WHERE organization_id=$1 AND id=$2`；无行返回 `ErrSandboxNotFound` |
| `ListSandboxes` | 可选 `type=$3/state=$4/worker_id=$5`，`created_at < $6`，`ORDER BY created_at DESC LIMIT $7` |
| `UpsertWorker` | `INSERT ... ON CONFLICT (id) DO UPDATE SET node_name,address,state,runtime,runtimes,kata_version,guest_kernel,docker_version,qemu_version,kvm,nested_virt,capabilities,max_sandboxes,active_sandboxes,last_heartbeat_at,updated_at` |
| `ListWorkers` | `SELECT ... FROM sandbox.sandbox_workers ORDER BY id` |
| `AppendLifecycleEvent` | `INSERT INTO sandbox.sandbox_lifecycle_events (organization_id,sandbox_id,event,actor,reason,detail) VALUES (...)` |
| `ReapExpired` | `UPDATE sandbox.sandboxes SET state='timed_out',stopped_at=now(),updated_at=now() WHERE state='running' AND expires_at < $1 RETURNING ...` |
| `CreateExecution` | `INSERT INTO sandbox.sandbox_executions (organization_id,sandbox_id,argv_summary,started_at) VALUES ($1,$2,$3,now()) RETURNING id` |
| `FinishExecution` | `UPDATE sandbox.sandbox_executions SET exit_code=$3,stdout_summary=$4,stderr_summary=$5,truncated=$6,ended_at=$7 WHERE organization_id=$1 AND id=$2` |
| `ListExecutions` | `SELECT ... WHERE organization_id=$1 AND sandbox_id=$2 ORDER BY started_at DESC LIMIT $3` |
| `ListLifecycleEvents` | `SELECT ... WHERE organization_id=$1 AND sandbox_id=$2 ORDER BY created_at ASC LIMIT $3` |

无行时返回 `ErrSandboxNotFound`（包级变量），不得返回空结构冒充成功。
- `ListSandboxes`：按 `type/state/worker` 可选过滤，`created_at < cursor`，`ORDER BY created_at DESC LIMIT`。
- `UpsertWorker`：`INSERT ... ON CONFLICT (id) DO UPDATE`，写 runtime/runtimes（各 runtime 的 `RuntimeInfo` JSONB）/capabilities/heartbeat；`runtime` 保存主 runtime（优先 kata），`runtimes` 保存完整映射。
- `ListWorkers`：`ORDER BY id`。
- `AppendLifecycleEvent`：插入 `detail` JSON。
- `ReapExpired`：`UPDATE ... SET state='timed_out' WHERE state='running' AND expires_at < $1 RETURNING ...`（Task）；Session/Persistent 留 Phase 2。
- `scanSandbox` 统一扫描函数；`labels` 由 JSONB 解码为 `map[string]string`，空对象返回 nil。Worker 扫描函数把 `capabilities` JSONB 数组解码为 `[]string`、`runtimes` JSONB 解码为 `map[string]RuntimeInfo`，空值返回 nil。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/storage/postgres -run 'TestSandboxTransitionCAS|TestSandboxRuntimeSchema' -v`
Expected: PASS（无 DB 时按既有 skip 规则跳过）

- [ ] **Step 5: 提交**

```bash
git add backend/internal/storage/postgres/sandbox_runtime.go backend/internal/storage/postgres/sandbox_runtime_test.go
git commit -m "feat(sandbox): add postgres sandbox store with CAS transitions"
```

---

### Task 5: Manager 状态机与调度器（纯逻辑）

**Files:**
- Create: `backend/internal/sandbox/manager/state.go`
- Create: `backend/internal/sandbox/manager/scheduler.go`
- Test: `backend/internal/sandbox/manager/state_test.go`
- Test: `backend/internal/sandbox/manager/scheduler_test.go`

**Interfaces:**
- Produces:
  - `manager.CanTransition(from, to protocol.SandboxState) bool`
  - `manager.WorkerLostState(t protocol.SandboxType) protocol.SandboxState`
  - `manager.SelectWorker(workers []protocol.WorkerStatus, need protocol.ResourceSpec, runtime string) (protocol.WorkerStatus, error)`：先按 `Capabilities` 过滤 runtime，再选剩余槽位最多的节点。
  - 错误 `manager.ErrNoCapacity`、`manager.ErrNoWorker`

- [ ] **Step 1: 写失败测试**

```go
package manager

import (
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestTransitions(t *testing.T) {
	ok := [][2]protocol.SandboxState{
		{protocol.StateRequested, protocol.StateScheduled},
		{protocol.StateScheduled, protocol.StateCreating},
		{protocol.StateCreating, protocol.StateRunning},
		{protocol.StateRunning, protocol.StateCompleted},
		{protocol.StateRunning, protocol.StateFailed},
		{protocol.StateRunning, protocol.StateDestroying},
		{protocol.StateDestroying, protocol.StateDestroyed},
	}
	for _, p := range ok {
		if !CanTransition(p[0], p[1]) {
			t.Fatalf("应允许 %s → %s", p[0], p[1])
		}
	}
	if !CanTransition(protocol.StateRunning, protocol.StateDegraded) {
		t.Fatal("running→degraded 应允许，否则 Worker 丢失无法迁移 Session")
	}
	bad := [][2]protocol.SandboxState{
		{protocol.StateRequested, protocol.StateRunning},
		{protocol.StateCompleted, protocol.StateRunning},
		{protocol.StateDestroyed, protocol.StateRunning},
	}
	for _, p := range bad {
		if CanTransition(p[0], p[1]) {
			t.Fatalf("不应允许 %s → %s", p[0], p[1])
		}
	}
	if got := WorkerLostState(protocol.SandboxTask); got != protocol.StateFailed {
		t.Fatalf("Task 丢失 Worker 应为 failed，实际 %s", got)
	}
	if got := WorkerLostState(protocol.SandboxSession); got != protocol.StateDegraded {
		t.Fatalf("Session 丢失 Worker 应为 degraded，实际 %s", got)
	}
}

func TestSelectWorker(t *testing.T) {
	workers := []protocol.WorkerStatus{
		{ID: "w1", State: "ready", MaxSandboxes: 4, ActiveSandboxes: 1, Capabilities: []string{"task", "kata"}},
		{ID: "w2", State: "ready", MaxSandboxes: 4, ActiveSandboxes: 3, Capabilities: []string{"task", "kata"}},
		{ID: "w3", State: "unavailable", MaxSandboxes: 8, Capabilities: []string{"task", "kata"}},
	}
	got, err := SelectWorker(workers, protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512}, "kata")
	if err != nil || got.ID != "w1" {
		t.Fatalf("应选择负载最低的 w1，实际 %v %v", got.ID, err)
	}
	if _, err = SelectWorker(workers[2:], protocol.ResourceSpec{}, "kata"); !errors.Is(err, ErrNoWorker) {
		t.Fatalf("应返回 ErrNoWorker，实际 %v", err)
	}
	if _, err = SelectWorker(workers, protocol.ResourceSpec{}, "runc"); !errors.Is(err, ErrNoWorker) {
		t.Fatalf("没有 runc 能力应返回 ErrNoWorker，实际 %v", err)
	}
	full := []protocol.WorkerStatus{{ID: "w1", State: "ready", MaxSandboxes: 1, ActiveSandboxes: 1, Capabilities: []string{"task", "kata"}}}
	if _, err = SelectWorker(full, protocol.ResourceSpec{}, "kata"); !errors.Is(err, ErrNoCapacity) {
		t.Fatalf("应返回 ErrNoCapacity，实际 %v", err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: FAIL（包不存在）

- [ ] **Step 3: 实现状态机与调度**

`state.go`：

```go
package manager

import "github.com/UzJu/Axivow/backend/internal/sandbox/protocol"

var transitions = map[protocol.SandboxState][]protocol.SandboxState{
	protocol.StateRequested:  {protocol.StateScheduled, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateScheduled:  {protocol.StateCreating, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateCreating:   {protocol.StateRunning, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateRunning:    {protocol.StateCompleted, protocol.StateFailed, protocol.StateTimedOut, protocol.StateCancelled, protocol.StateDestroying, protocol.StateDegraded},
	protocol.StateCompleted:  {protocol.StateDestroying},
	protocol.StateFailed:     {protocol.StateDestroying},
	protocol.StateTimedOut:   {protocol.StateDestroying},
	protocol.StateCancelled:  {protocol.StateDestroying},
	protocol.StateDegraded:   {protocol.StateDestroying, protocol.StateDestroyed},
	protocol.StateDestroying: {protocol.StateDestroyed, protocol.StateFailed},
}

func CanTransition(from, to protocol.SandboxState) bool {
	for _, candidate := range transitions[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

func WorkerLostState(t protocol.SandboxType) protocol.SandboxState {
	if t == protocol.SandboxTask {
		return protocol.StateFailed
	}
	return protocol.StateDegraded
}
```

`scheduler.go`：

```go
package manager

import (
	"errors"
	"slices"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

var (
	ErrNoWorker   = errors.New("没有可用的 Sandbox Worker")
	ErrNoCapacity = errors.New("Sandbox Worker 容量不足")
	// ErrAssessmentConflict 表示同一 (taskID, attempt) 的评估已由另一个请求持有或已结束。
	ErrAssessmentConflict = errors.New("评估尝试已在进行或已结束")
)

// SelectWorker 先按 runtime 能力过滤，再选择 ready 且剩余槽位最多的 Worker；并列时按 ID 稳定排序。
func SelectWorker(workers []protocol.WorkerStatus, need protocol.ResourceSpec, runtime string) (protocol.WorkerStatus, error) {
	if runtime == "" {
		runtime = "kata"
	}
	var best protocol.WorkerStatus
	found, matched := false, false
	for _, w := range workers {
		if w.State != "ready" || w.MaxSandboxes <= 0 || !slices.Contains(w.Capabilities, runtime) {
			continue
		}
		matched = true
		if w.ActiveSandboxes >= w.MaxSandboxes {
			continue
		}
		if !found || (w.MaxSandboxes-w.ActiveSandboxes) > (best.MaxSandboxes-best.ActiveSandboxes) ||
			((w.MaxSandboxes-w.ActiveSandboxes) == (best.MaxSandboxes-best.ActiveSandboxes) && w.ID < best.ID) {
			best, found = w, true
		}
	}
	if found {
		return best, nil
	}
	if matched {
		return protocol.WorkerStatus{}, ErrNoCapacity
	}
	return protocol.WorkerStatus{}, ErrNoWorker
}
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/manager/state.go backend/internal/sandbox/manager/scheduler.go backend/internal/sandbox/manager/state_test.go backend/internal/sandbox/manager/scheduler_test.go
git commit -m "feat(sandbox): add manager state machine and worker scheduler"
```

---

### Task 6: Manager 领域服务（创建/查询/销毁/评估/对账）

**Files:**
- Create: `backend/internal/sandbox/manager/service.go`
- Test: `backend/internal/sandbox/manager/service_test.go`

**Interfaces:**
- Consumes: Task 4 的 `Store` 方法形状、Task 5 的调度器、`sandbox.Observation`
- Produces:
  - `manager.Store` 接口（方法同 Task 4）
  - `manager.WorkerPool` 接口
  - `manager.Service` 与 `NewService(logger, store, workers, Options)`
  - `(*Service).Create(ctx, req, idempotencyKey) (protocol.Sandbox, error)`
  - `(*Service).Get/List/Delete/Assessment/Reconcile`
  - `(*Service).Workers(ctx) ([]protocol.WorkerStatus, error)`（读 `sandbox_workers`，供 Manager API 与控制台）
  - `Assessment` 是 Skill 评估 adapter 的便捷入口；通用消费者只使用 `Create/Exec/Delete`，不依赖评估 payload。
  - `(*Service).RegisterWorker(ctx, protocol.WorkerStatus) error`（写 `sandbox_workers` 并调用 `WorkerPool.Upsert`）
  - `(*Service).Executions/Events/Logs`（控制台详情读取）

- [ ] **Step 1: 写失败测试**

```go
package manager

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type fakeStore struct {
	created  protocol.Sandbox
	workerID string
	state    protocol.SandboxState
	events   []string
}

func (f *fakeStore) CreateSandbox(_ context.Context, req protocol.CreateSandboxRequest, _ string) (protocol.Sandbox, error) {
	f.created = protocol.Sandbox{ID: "sb-1", OrganizationID: req.OrganizationID, Type: req.Type, Runtime: req.EffectiveRuntime(), State: protocol.StateRequested}
	return f.created, nil
}
func (f *fakeStore) GetSandbox(context.Context, string, string) (protocol.Sandbox, error) { return f.created, nil }
func (f *fakeStore) ListSandboxes(context.Context, string, SandboxFilter) ([]protocol.Sandbox, error) { return []protocol.Sandbox{f.created}, nil }
func (f *fakeStore) ListWorkers(context.Context) ([]protocol.WorkerStatus, error) {
	return []protocol.WorkerStatus{{ID: "w1", State: "ready", MaxSandboxes: 2, Capabilities: []string{"task", "kata"}}}, nil
}
func (f *fakeStore) TransitionSandbox(_ context.Context, _ string, _ string, _ []protocol.SandboxState, to protocol.SandboxState, fields TransitionFields) (bool, error) {
	f.state = to
	f.workerID = fields.WorkerID
	return true, nil
}
func (f *fakeStore) AppendLifecycleEvent(_ context.Context, ev LifecycleEvent) error { f.events = append(f.events, ev.Event); return nil }
func (f *fakeStore) ReapExpired(context.Context, time.Time) ([]protocol.Sandbox, error) { return nil, nil }
func (f *fakeStore) UpsertWorker(context.Context, protocol.WorkerStatus) error { return nil }
func (f *fakeStore) CreateExecution(context.Context, protocol.Execution) (string, error) { return "ex-1", nil }
func (f *fakeStore) FinishExecution(context.Context, string, string, int, string, string, bool, time.Time) error {
	return nil
}
func (f *fakeStore) ListExecutions(context.Context, string, string, int) ([]protocol.Execution, error) {
	return nil, nil
}
func (f *fakeStore) ListLifecycleEvents(context.Context, string, string, int) ([]protocol.LifecycleEvent, error) {
	return nil, nil
}

type fakePool struct{ createdID string }

func (f *fakePool) Create(_ context.Context, workerID, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error) {
	f.createdID = workerID
	return protocol.WorkerCreateResult{ContainerID: "c-1", Runtime: protocol.RuntimeInfo{Name: req.EffectiveRuntime(), GuestKernel: "6.1.0"}}, nil
}
func (f *fakePool) Exec(context.Context, string, string, protocol.ExecRequest) (protocol.ExecResult, error) { return protocol.ExecResult{}, nil }
func (f *fakePool) Destroy(context.Context, string, string) error { return nil }
func (f *fakePool) Assessment(context.Context, string, string, protocol.AssessmentTask) (sandbox.Observation, error) {
	return sandbox.Observation{State: "completed", ScenarioID: sandbox.ScenarioID}, nil
}
func (f *fakePool) Upsert(protocol.WorkerStatus) error { return nil }
func (f *fakePool) Remove(string)                     {}

func TestServiceCreateSchedulesAndRuns(t *testing.T) {
	store := &fakeStore{}
	pool := &fakePool{}
	svc := NewService(nil, store, pool, Options{})
	sb, err := svc.Create(context.Background(), protocol.CreateSandboxRequest{
		OrganizationID: "org-1", Type: protocol.SandboxTask,
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	}, "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	if sb.ID != "sb-1" || pool.createdID != "w1" || store.state != protocol.StateRunning || store.workerID != "w1" {
		t.Fatalf("调度结果不符: %+v pool=%q state=%s worker=%s", sb, pool.createdID, store.state, store.workerID)
	}
	if len(store.events) == 0 {
		t.Fatal("应写入生命周期事件")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -run TestServiceCreateSchedulesAndRuns -v`
Expected: FAIL（`Service` 未定义）

- [ ] **Step 3: 实现服务**

`service.go` 结构（`SandboxFilter`、`TransitionFields`、`LifecycleEvent` 使用 `protocol` 类型的别名，确保 `postgres.Store` 能结构化满足接口）：

```go
type SandboxFilter = protocol.SandboxFilter
type TransitionFields = protocol.TransitionFields
type LifecycleEvent = protocol.LifecycleEvent

type Store interface {
	CreateSandbox(context.Context, protocol.CreateSandboxRequest, string) (protocol.Sandbox, error)
	GetSandbox(context.Context, string, string) (protocol.Sandbox, error)
	ListSandboxes(context.Context, string, protocol.SandboxFilter) ([]protocol.Sandbox, error)
	TransitionSandbox(context.Context, string, string, []protocol.SandboxState, protocol.SandboxState, protocol.TransitionFields) (bool, error)
	ListWorkers(context.Context) ([]protocol.WorkerStatus, error)
	UpsertWorker(context.Context, protocol.WorkerStatus) error
	AppendLifecycleEvent(context.Context, protocol.LifecycleEvent) error
	ReapExpired(context.Context, time.Time) ([]protocol.Sandbox, error)
	CreateExecution(context.Context, protocol.Execution) (string, error)
	FinishExecution(context.Context, string, string, int, string, string, bool, time.Time) error
	ListExecutions(context.Context, string, string, int) ([]protocol.Execution, error)
	ListLifecycleEvents(context.Context, string, string, int) ([]protocol.LifecycleEvent, error)
}

type WorkerPool interface {
	Create(context.Context, string, string, protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error)
	Exec(context.Context, string, string, protocol.ExecRequest) (protocol.ExecResult, error)
	Destroy(context.Context, string, string) error
	Assessment(context.Context, string, string, protocol.AssessmentTask) (sandbox.Observation, error)
	Upsert(protocol.WorkerStatus) error
	Remove(id string)
}

type Options struct {
	MaxSandboxesPerOrg int
	ReconcileInterval  time.Duration
	Now                func() time.Time
}

type Service struct {
	logger  *slog.Logger
	store   Store
	workers WorkerPool
	opts    Options
}

func (s *Service) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}
```

`Create` 流程（必须按此顺序）：

```go
func (s *Service) Create(ctx context.Context, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error) {
	if err := protocol.ValidateCreate(req); err != nil {
		return protocol.Sandbox{}, err
	}
	sb, err := s.store.CreateSandbox(ctx, req, idempotencyKey)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	if sb.State != protocol.StateRequested {
		return sb, nil // 幂等重放
	}
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	w, err := SelectWorker(workers, req.Resources, req.EffectiveRuntime())
	if err != nil {
		_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
			[]protocol.SandboxState{protocol.StateRequested}, protocol.StateFailed,
			protocol.TransitionFields{FailureReason: err.Error()})
		return protocol.Sandbox{}, err
	}
	for _, step := range []struct{ from, to protocol.SandboxState }{
		{protocol.StateRequested, protocol.StateScheduled},
		{protocol.StateScheduled, protocol.StateCreating},
	} {
		ok, err := s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
			[]protocol.SandboxState{step.from}, step.to,
			protocol.TransitionFields{WorkerID: w.ID})
		if err != nil || !ok {
			return s.store.GetSandbox(ctx, sb.OrganizationID, sb.ID)
		}
	}
	created, err := s.workers.Create(ctx, w.ID, sb.ID, req)
	if err != nil {
		_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
			[]protocol.SandboxState{protocol.StateCreating}, protocol.StateFailed,
			protocol.TransitionFields{FailureReason: err.Error()})
		_ = s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
			OrganizationID: sb.OrganizationID, SandboxID: sb.ID,
			Event: "failed", Reason: err.Error()})
		return protocol.Sandbox{}, err
	}
	if created.Runtime.Name != req.EffectiveRuntime() {
		_ = s.workers.Destroy(ctx, w.ID, sb.ID)
		_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
			[]protocol.SandboxState{protocol.StateCreating}, protocol.StateFailed,
			protocol.TransitionFields{FailureReason: "runtime_mismatch"})
		return protocol.Sandbox{}, fmt.Errorf("runtime_mismatch: 请求 %s，实际 %s", req.EffectiveRuntime(), created.Runtime.Name)
	}
	now := s.now()
	_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateCreating}, protocol.StateRunning,
		protocol.TransitionFields{WorkerID: w.ID, GuestKernel: created.Runtime.GuestKernel, StartedAt: &now})
	_ = s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: sb.OrganizationID, SandboxID: sb.ID, Event: "running",
		Detail: map[string]any{"worker_id": w.ID, "runtime": created.Runtime.Name}})
	return s.store.GetSandbox(ctx, sb.OrganizationID, sb.ID)
}
```

`Delete`：读取；若终态且不是 `timed_out` 直接返回；`timed_out` 仍需执行 `workers.Destroy` 清理残留容器；CAS 当前状态→`destroying`；调 `workers.Destroy`；CAS→`destroyed`；失败保持 `destroying` 并记录原因。

`Assessment`：选择 Worker；用 `OrganizationID=task.OrganizationID`、`req.Type=task`、`Runtime="kata"`（Skill 评估禁止 runc）、`ImageRef=task.ImageRef`、`ImageDigest=task.ImageDigest`、`Resources{Profile:"small",CPUMilli:1000,MemoryMB:512,PIDs:128,TimeoutSeconds:300}`、`Labels{"consumer":"skill-assessment","task_id":task.TaskID,"attempt":task.Attempt}` 创建记录（幂等键 `assessment-run-<taskID>-<attempt>`：同一 attempt 的重复 HTTP 请求命中同一行，不同 attempt 是独立执行，不复用上次 Sandbox）；若组织为空或 attempt≤0 直接拒绝，不得写入空组织行或 0 尝试；`CreateSandbox` 若返回已存在且状态不是 `requested` 的行（并发同 attempt 请求或历史残留），返回 `ErrAssessmentConflict`（HTTP 409），不得复用终态行重跑；随后依次 CAS `requested→scheduled`、`scheduled→creating`，任一步失败同样返回 `ErrAssessmentConflict`；创建一条 `sandbox_executions` 记录（`argv_summary="assessment harness"`）；调 `workers.Assessment(workerID, sandboxID, task)`，Worker Harness 必须在该 sandboxID 下创建并销毁容器；成功后用 Worker 的 `Runtime` 写入 `worker_id/runtime/guest_kernel` 并迁移 `creating→running→completed`（Phase 3 增加 `Observation.Evidence.Runtime` 后改为优先使用它），失败迁移 `failed`；用 `Observation.ExitCode/DurationMS` 与 `LogSummary` 结束该 execution；原样返回 `Observation`。

`Executions(ctx, orgID, sandboxID, limit)` / `Events(ctx, orgID, sandboxID, limit)`：校验 Sandbox 归属后读取；默认 50、上限 200。

`Logs(ctx, orgID, sandboxID, executionID)`：读取单条 execution，返回其上界摘要；不存在返回 `ErrExecutionNotFound`。不读取容器原始日志，避免绕过脱敏。

`RegisterWorker`：校验 ID/Address/容量后写 `UpsertWorker`（`last_heartbeat_at=now`），再调 `workers.Upsert(status)` 加入 HTTP 池；同一 ID 心跳幂等更新。注册失败不会删除已有记录，但 Manager 会在 `Reconcile` 中按心跳超时标记 `offline`。

`Workers`：直接返回 `store.ListWorkers`；控制台与 Manager 内部调度共用同一份 `sandbox_workers` 记录，不维护第二份内存清单。

`Reconcile`：读取 Worker 心跳；超过 30 秒未心跳标记 `offline` 并从 HTTP 池 `Remove`（记录保留，重新注册时恢复）；对 `offline` Worker 上的活动 Sandbox 按 `WorkerLostState` 迁移；调用 `ReapExpired` 并把结果置 `timed_out`。对每个已超时 Sandbox 继续调用 `workers.Destroy` 清理容器与 Task tmpfs，成功后 CAS `timed_out→destroying→destroyed`；销毁失败保留 `timed_out` 并记录原因；下一轮通过 `ListSandboxes(state=timed_out)` 重试销毁，不得把“已标超时”当作已清理。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/manager/service.go backend/internal/sandbox/manager/service_test.go
git commit -m "feat(sandbox): add manager lifecycle service"
```

---

### Task 7: Manager HTTP API（mTLS）与 Worker 客户端

**Files:**
- Create: `backend/internal/sandbox/manager/http.go`
- Create: `backend/internal/sandbox/manager/workerclient.go`
- Test: `backend/internal/sandbox/manager/http_test.go`
- Test: `backend/internal/sandbox/manager/workerclient_test.go`

**Interfaces:**
- Produces:
  - `manager.API` 接口（测试替换）：`Create/Get/List/Delete/Assessment/Workers/Executions/Events/Logs/RegisterWorker`
  - `manager.NewHandler(api API, logger *slog.Logger) http.Handler`
  - `manager.NewServer(cfg ServerConfig, api API) (*http.Server, error)`（TLS 1.3 + RequireAndVerifyClientCert）
  - `manager.NewHTTPWorkerPool(tls WorkerTLSConfig) (*HTTPWorkerPool, error)` 实现 `WorkerPool`
  - `(*HTTPWorkerPool).Upsert(status protocol.WorkerStatus) error`、`Remove(id string)`（Worker 自注册后动态加入/移除）

- [ ] **Step 1: 写失败测试**

```go
package manager

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type stubAPI struct{ created bool }

func (s *stubAPI) Create(context.Context, protocol.CreateSandboxRequest, string) (protocol.Sandbox, error) {
	s.created = true
	return protocol.Sandbox{ID: "sb-1", State: protocol.StateRequested}, nil
}
func (s *stubAPI) Get(context.Context, string, string) (protocol.Sandbox, error) { return protocol.Sandbox{}, nil }
func (s *stubAPI) List(context.Context, string, SandboxFilter) ([]protocol.Sandbox, error) { return nil, nil }
func (s *stubAPI) Delete(context.Context, string, string, string) error { return nil }
func (s *stubAPI) Assessment(context.Context, protocol.AssessmentTask) (sandbox.Observation, error) { return sandbox.Observation{}, nil }
func (s *stubAPI) Workers(context.Context) ([]protocol.WorkerStatus, error) { return nil, nil }
func (s *stubAPI) RegisterWorker(context.Context, protocol.WorkerStatus) error { return nil }
func (s *stubAPI) Executions(context.Context, string, string, int) ([]protocol.Execution, error) {
	return nil, nil
}
func (s *stubAPI) Events(context.Context, string, string, int) ([]protocol.LifecycleEvent, error) {
	return nil, nil
}
func (s *stubAPI) Logs(context.Context, string, string, string) (protocol.Execution, error) {
	return protocol.Execution{}, nil
}

func TestHandlerCreateRejectsUnknownFields(t *testing.T) {
	api := &stubAPI{}
	srv := httptest.NewServer(NewHandler(api, nil))
	defer srv.Close()
	body := `{"organization_id":"o","type":"task","image_ref":"r","image_digest":"sha256:` + strings.Repeat("a", 64) + `","resources":{"profile":"small","cpu_milli":1000,"memory_mb":512,"pids":128,"timeout_seconds":300},"ttl_seconds":900,"privileged":true}`
	res, err := http.Post(srv.URL+"/internal/v1/sandboxes", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("未知字段应返回 400，实际 %d", res.StatusCode)
	}
	if api.created {
		t.Fatal("非法请求不得创建 Sandbox")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -run TestHandlerCreateRejectsUnknownFields -v`
Expected: FAIL

- [ ] **Step 3: 实现 Handler**

`http.go` 使用 `http.NewServeMux`，路由：

```text
GET  /healthz
GET  /internal/v1/sandboxes?organization_id=&type=&state=&limit=&before=
POST /internal/v1/sandboxes
GET  /internal/v1/sandboxes/{id}
DELETE /internal/v1/sandboxes/{id}
GET  /internal/v1/sandboxes/{id}/executions
GET  /internal/v1/sandboxes/{id}/events
GET  /internal/v1/sandboxes/{id}/logs
POST /internal/v1/assessment-tasks
GET  /internal/v1/workers
POST /internal/v1/workers/register
```

- `POST /internal/v1/workers/register` 同时承载注册与心跳：请求体为 `protocol.WorkerStatus`，mTLS 客户端证书已由 `NewServer` 校验；Handler 只做字段校验（ID、Address 为 https、容量范围），调用 `API.RegisterWorker`。Worker 每 15 秒重发一次，Manager 用 `last_heartbeat_at` 判断存活。
- `GET /internal/v1/sandboxes` 将 `organization_id`（必填）、`type`、`state`、`worker_id`、`limit`（默认 50、上限 200）、`before`（RFC3339）解析为 `protocol.SandboxFilter` 后调用 `API.List`；不得把组织过滤交给调用方拼接 SQL。

- 请求体上限：普通 JSON 1 MiB；`POST /internal/v1/assessment-tasks` 72 MiB（Skill 归档上限），不得套用 1 MiB 导致评估全部 413；Phase 2 文件上传另按 50 MiB 流式处理。
- 每个请求体 `http.MaxBytesReader` + `DisallowUnknownFields`（文件流除外）。
- `Idempotency-Key` 请求头必填（创建与评估），长度 1–128。
- 错误映射：校验失败 400；无 Worker/容量 503；冲突 409（评估路由的 `ErrAssessmentConflict` 返回 409 `assessment_conflict`）；其他 500。
- `GET /healthz` 不依赖 DB，返回进程存活与版本。

`NewServer` 复用现有 Runner 模式：

```go
func NewServer(cfg ServerConfig, api API) (*http.Server, error) {
	pool, cert, err := loadServerTLS(cfg.CertFile, cfg.KeyFile, cfg.ClientCAFile)
	if err != nil {
		return nil, err
	}
	return &http.Server{
		Addr: cfg.Listen, Handler: NewHandler(api, nil),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 10 * time.Minute, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert},
	}, nil
}
```

- [ ] **Step 4: 实现 Worker 客户端**

`workerclient.go`：

```go
type WorkerTLSConfig struct {
	CAFile   string
	CertFile string
	KeyFile  string
	Timeout  time.Duration
}

type HTTPWorkerPool struct {
	mu      sync.RWMutex
	tls     WorkerTLSConfig
	workers map[string]*workerHTTP
}

func NewHTTPWorkerPool(tlsCfg WorkerTLSConfig) (*HTTPWorkerPool, error) {
	if tlsCfg.CAFile == "" || tlsCfg.CertFile == "" || tlsCfg.KeyFile == "" {
		return nil, errors.New("worker client CA、证书与私钥必填")
	}
	return &HTTPWorkerPool{tls: tlsCfg, workers: make(map[string]*workerHTTP)}, nil
}

// Upsert 由 Worker 注册/心跳触发；同一 ID 重连会替换 base URL 与客户端。
func (p *HTTPWorkerPool) Upsert(status protocol.WorkerStatus) error {
	if status.ID == "" || status.Address == "" {
		return errors.New("worker id 与 address 必填")
	}
	u, err := url.Parse(status.Address)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("worker address 必须是无用户信息、无查询与片段的 https 地址")
	}
	client, err := tlsHTTPClient(p.tls.CAFile, p.tls.CertFile, p.tls.KeyFile, p.tls.Timeout)
	if err != nil {
		return fmt.Errorf("worker %s: %w", status.ID, err)
	}
	p.mu.Lock()
	p.workers[status.ID] = &workerHTTP{base: strings.TrimRight(status.Address, "/"), http: client}
	p.mu.Unlock()
	return nil
}

func (p *HTTPWorkerPool) Remove(id string) {
	p.mu.Lock(); delete(p.workers, id); p.mu.Unlock()
}

func (p *HTTPWorkerPool) get(id string) (*workerHTTP, bool) {
	p.mu.RLock(); w, ok := p.workers[id]; p.mu.RUnlock()
	return w, ok
}

func (p *HTTPWorkerPool) Create(ctx context.Context, workerID, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error) {
	w, ok := p.get(workerID)
	if !ok {
		return protocol.WorkerCreateResult{}, ErrWorkerUnavailable
	}
	// POST {w.base}/v1/sandboxes/{sandboxID}；非 200 映射为 ErrWorkerUnavailable
}
func (p *HTTPWorkerPool) Exec(...) (protocol.ExecResult, error)      // POST /v1/sandboxes/{id}/exec
func (p *HTTPWorkerPool) Destroy(...) error                          // DELETE /v1/sandboxes/{id}
func (p *HTTPWorkerPool) Assessment(...) (sandbox.Observation, error) // POST /v1/sandboxes/{id}/assessment-tasks
```

新增错误 `ErrWorkerUnavailable`；测试用 `httptest.NewServer` 构造 `workerHTTP`（包内测试直接注入 `http.Client`）。Manager 启动时从 `sandbox.sandbox_workers` 读取已有记录并逐条 `Upsert`，所以重启不会丢失已注册节点；新节点只需启动 Worker 并注册，不需要改 Manager 配置。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add backend/internal/sandbox/manager/http.go backend/internal/sandbox/manager/workerclient.go backend/internal/sandbox/manager/http_test.go backend/internal/sandbox/manager/workerclient_test.go
git commit -m "feat(sandbox): add manager mTLS API and worker client"
```

---

### Task 8: 删除旧 Runner 进程并把 Harness 迁入 Worker

**Files:**
- Delete: `backend/cmd/axivow-sandbox-runner/`
- Delete: `backend/internal/sandbox/server.go`、`server_test.go`
- Delete: `configs/sandbox-runner.yaml`
- Delete: `deployments/sandbox-runner/`
- Delete: `docs/operations/sandbox-runner.md`（由 Task 16 的 `sandbox-runtime.md` 取代）
- Move: `backend/internal/sandbox/runner.go` → `backend/internal/sandbox/worker/harness.go`
- Move: `backend/internal/sandbox/runner_test.go` → `backend/internal/sandbox/worker/harness_test.go`
- Modify: `backend/internal/sandbox/types.go`（`Observation.LogSummary` 与长度校验）
- Modify: `backend/internal/sandbox/validate.go`（`ValidateObservation` 限制 `LogSummary` ≤32 KiB）
- Modify: `backend/README.md`（入口列表改为 Manager/Worker）
- Modify: `configs/README.md`（移除 sandbox-runner 样例）
- Modify: `README.md`（评测运行时改为 Kata，注明 runc 仅用户工作区可选）
- Modify: `docs/architecture/README.md`（审计文档标注为历史）
- Modify: `docs/development/skill-static-model-configuration.md`（沙箱部署指向 Manager/Worker）
- Modify: `docs/architecture/phase-1-implementation-details.md:84`（旧 Runner 链接改为 Kata 运维手册）
- Create: `backend/internal/sandbox/worker/runtime.go`
- Test: `backend/internal/sandbox/worker/runtime_test.go`

> `client.go` 在 Task 12 删除；Task 8 先保持其编译，避免中途断链。

**Interfaces:**
- Produces:
  - `worker.NewHarness(docker, image, profile string, models *modelprovider.Manager, concurrency int, runtimeName string) (*Harness, error)`
  - `(*Harness).EvaluateInSandbox(ctx, sandboxID string, task protocol.AssessmentTask) (sandbox.Observation, error)`：容器名、标签、镜像（`task.ImageRef/ImageDigest`）和清理都使用任务内容；这是 Worker 评估路由的入口。
  - `(*Harness).Evaluate(ctx, taskID, hash string, archive []byte) (sandbox.Observation, error)`：无组织的单测辅助方法，Worker 内部生成临时 sandboxID 与配置镜像后委托 `EvaluateInSandbox`；不再声明实现 `sandbox.Evaluator`。
  - `worker.VerifyRuntime(ctx, docker, runtimeName string) (protocol.RuntimeInfo, error)`
  - `worker.InspectRuntime(ctx, docker, containerID, runtimeName string) error`
- 不再存在 `sandbox.NewRunner`、`sandbox.NewServer`、`axivow-sandbox-runner` 进程或对应配置；`sandbox.NewClient` 在 Task 12 删除。

- [ ] **Step 1: 迁移 Harness 到 Worker 包**

```bash
git mv backend/internal/sandbox/runner.go backend/internal/sandbox/worker/harness.go
git mv backend/internal/sandbox/runner_test.go backend/internal/sandbox/worker/harness_test.go
```

- `package sandbox` 改为 `package worker`。
- `NewRunner` 改名为 `NewHarness`，`Runner` 类型改名为 `Harness`；构造参数追加 `runtimeName`，空值或非 `kata` 直接报错，不默认 `runsc`。Skill 评估固定 `kata`，不随 Worker `runtimes` 中是否启用 `runc` 改变。
- 把 `runner.go` 中硬编码的 `--runtime=runsc` 改为 `--runtime=` + `h.runtime`。
- Harness 仍是 Worker 内部的评估实现，只在本机 Docker 上创建 Kata 容器；不再提供 HTTP Server、独立二进制或 mTLS 客户端。容器镜像以 `AssessmentTask.ImageRef/ImageDigest` 为准，必须命中 Worker `image_allowlist`；缺失或不匹配直接失败，不得回退到配置 `image`。
- `EvaluateInSandbox` 的容器名固定为 `axivow-sbx-<sandboxID>`，标签 `axivow.sandbox=true`、`axivow.sandbox.id=<sandboxID>`，结束/失败都按该 sandboxID 清理；只有 `Evaluate` 的单测路径在 sandboxID 为空时生成 `eval-<taskID>`，生产 Handler 拒绝空 id。
- `worker` 包导入 `backend/internal/sandbox` 使用 `Observation/Evidence`，反向依赖不存在。

- [ ] **Step 2: 删除旧进程与部署定义**

```bash
git rm -r backend/cmd/axivow-sandbox-runner backend/internal/sandbox/server.go backend/internal/sandbox/server_test.go
git rm configs/sandbox-runner.yaml docs/operations/sandbox-runner.md
git rm -r deployments/sandbox-runner
```

- 删除后执行 `grep -rn "axivow-sandbox-runner\|sandbox.NewRunner\|sandbox.NewServer\|SandboxExecutor" backend configs deployments Makefile`，结果必须为空（`client.go` 的 `sandbox.NewClient` 暂时保留到 Task 12）。
- `backend/internal/sandbox/types.go`、`evidence.go`、`relay.go`、`validate.go` 保留为 Harness 共享库，不包含进程入口。

- [ ] **Step 2b: 同步仓库说明**

- `backend/README.md`：删除 `cmd/axivow-sandbox-runner/` 条目，改为 `cmd/axivow-sandbox-manager/`（控制面生命周期与调度）与 `cmd/axivow-sandbox-worker/`（Kata/runc 执行节点）。
- `configs/README.md`：样例列表移除 `sandbox-runner.yaml`，改为 `sandbox-manager.yaml`、`sandbox-worker.yaml`（Task 10/11 创建）。
- 根 `README.md`：把“不可信评测使用独立 gVisor runner”改为“不可信评测使用独立 Kata Sandbox Worker 节点（Docker + QEMU/KVM，不在 Control Plane Compose 内）；用户 Session/Persistent 可在部署开关下选择 runc 普通容器”。
- `docs/architecture/README.md`：把 `sandbox-runtime-audit.md` 标为“历史审计（旧 gVisor Runner）”，当前目标以 `sandbox-runtime-architecture.md` 为准。
- `docs/development/skill-static-model-configuration.md`：把“沙箱使用独立 Linux Runner（backend/cmd/axivow-sandbox-runner）”改为“沙箱使用独立 Sandbox Worker 节点（Kata 默认，runc 仅用户工作区可选），由 Manager 调度；未部署或未通过真实节点验证时不得宣称可生产运行”。
- `docs/architecture/phase-1-implementation-details.md:84`：把 `docs/operations/sandbox-runner.md` 链接改为 `docs/operations/sandbox-runtime.md`，并把“gVisor runsc 专用 VM 验收”改为“Kata 节点验收”。

- [ ] **Step 3: 写 Kata 校验测试**

`worker/runtime_test.go` 使用假 docker 脚本：

```go
func TestVerifyRuntimeRejectsMissingKata(t *testing.T) {
	dir := t.TempDir()
	docker := writeFakeDocker(t, dir, map[string]string{
		"info --format {{json .Runtimes}}": `{"runc":{"path":"runc"}}`,
	})
	_, err := VerifyRuntime(context.Background(), docker, "kata")
	if err == nil || !strings.Contains(err.Error(), "kata") {
		t.Fatalf("缺少 kata runtime 必须失败，实际 %v", err)
	}
}

func TestVerifyRuntimeReportsGuestKernel(t *testing.T) {
	previous := kvmAvailable
	kvmAvailable = func() bool { return true }
	t.Cleanup(func() { kvmAvailable = previous })

	dir := t.TempDir()
	docker := writeFakeDocker(t, dir, map[string]string{
		"info --format {{json .Runtimes}}":     `{"kata":{"path":"/opt/kata/bin/kata-runtime"}}`,
		"run --rm --runtime kata":              "6.1.0-kata\n",
		"version --format {{.Server.Version}}": "26.1.0\n",
	})
	info, err := VerifyRuntime(context.Background(), docker, "kata")
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "kata" || info.GuestKernel != "6.1.0-kata" || info.DockerVersion != "26.1.0" {
		t.Fatalf("能力信息不完整: %+v", info)
	}
}
```

- `VerifyRuntime` 按 runtime 名称校验：`kata` 校验 Docker 已注册 `kata`、能启动 Kata 自检容器拿到 Guest Kernel、`/dev/kvm` 存在；`runc` 校验 Docker 已注册 `runc`，返回 `RuntimeInfo{Name:"runc"}`，不要求 KVM。任一配置项失败只影响对应能力。
- `InspectRuntime(ctx, docker, name, runtime)` 校验容器实际 runtime 等于请求值，用于创建后复核；`runc` 容器不得被记成 `kata`。

- [ ] **Step 4: 保留日志摘要**

- `types.go`：`Observation` 增加 `LogSummary string json:"log_summary,omitempty"`；Harness 在结束前把 `transcript` 用现有 secrets 脱敏、截断到 32 KiB 后写入。
- `ValidateObservation` 拒绝超长值；日志摘要只用于控制台展示，不进入 findings 证据链。
- `validate.go` 的错误字符串 `sandbox_runner_busy`/`sandbox_runner_unavailable` 改为 `sandbox_busy`/`sandbox_unavailable`；共享库注释中的“Runner”改为“Harness/Worker”。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/sandbox ./backend/internal/sandbox/worker -v`
Expected: PASS；旧 Runner 测试已删除，Worker Harness 测试通过。

- [ ] **Step 6: 提交**

```bash
git add backend/internal/sandbox/worker backend/internal/sandbox/types.go backend/internal/sandbox/validate.go backend/README.md configs/README.md README.md docs/architecture/README.md docs/development/skill-static-model-configuration.md docs/architecture/phase-1-implementation-details.md
git add -u backend/internal/sandbox/runner.go backend/internal/sandbox/runner_test.go backend/internal/sandbox/server.go backend/internal/sandbox/server_test.go backend/cmd/axivow-sandbox-runner configs/sandbox-runner.yaml docs/operations/sandbox-runner.md deployments/sandbox-runner
git commit -m "refactor(sandbox): delete legacy runner process and move harness to worker"
```

---

### Task 9: Worker Task Sandbox 执行器

**Files:**
- Create: `backend/internal/sandbox/worker/executor.go`
- Test: `backend/internal/sandbox/worker/executor_test.go`

**Interfaces:**
- Produces:
  - `worker.NewExecutor(docker string, runtimes []string, imageAllowlist []string) (*Executor, error)`
  - `(*Executor).SetRuntimeInfo(name string, info protocol.RuntimeInfo)`：Worker 启动校验后注入各 runtime 的 `RuntimeInfo`，创建结果按请求 runtime 返回。
  - `(*Executor).Create(ctx, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error)`
  - `(*Executor).Exec(ctx, sandboxID string, req protocol.ExecRequest) (protocol.ExecResult, error)`
  - `(*Executor).Destroy(ctx, sandboxID string) error`
  - `(*Executor).Stats(ctx, sandboxID string) (protocol.ResourceUsage, error)`（`ResourceUsage` 在 protocol 中补充 `cpu_milli/memory_mb/pids/disk_mb`）
  - `(*Executor).SetSecurityProfiles(seccomp, apparmor string)`：Worker 启动时从配置注入；空值使用 Docker 默认。

- [ ] **Step 1: 写失败测试**

```go
func baseCreate() protocol.CreateSandboxRequest {
	return protocol.CreateSandboxRequest{
		OrganizationID: "org-1",
		Type:           protocol.SandboxTask,
		ImageRef:       "registry.example/runner",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	}
}

func writeRecordingDocker(t *testing.T, dir, argsFile string, outputs map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "docker")
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\nset -euo pipefail\nprintf '%s\\n' \"$*\" >> \"$AXIVOW_TEST_ARGS\"\ncase \"$*\" in\n")
	for match, out := range outputs {
		b.WriteString("  *\"" + match + "\"*) printf '%b' \"" + strings.ReplaceAll(out, "\"", "\\\"") + "\"; exit 0;;\n")
	}
	b.WriteString("  *\"inspect --format {{.Id}}\"*) echo c-1; exit 0;;\n")
	b.WriteString("  *\"inspect -f {{.Id}}\"*) echo c-1; exit 0;;\n")
	b.WriteString("esac\nexit 0\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXIVOW_TEST_ARGS", argsFile)
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExecutorCreateUsesKataAndSecurityFlags(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	docker := writeRecordingDocker(t, dir, argsFile, map[string]string{
		"inspect --format {{.HostConfig.Runtime}}": "kata\n",
	})
	ex, err := NewExecutor(docker, []string{"kata"}, []string{"registry.example/runner@sha256:" + strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ex.Create(context.Background(), "sb-1", protocol.CreateSandboxRequest{
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	})
	if err != nil {
		t.Fatal(err)
	}
	args := readFile(t, argsFile)
	for _, want := range []string{"--runtime=kata", "--network=none", "--read-only", "--cap-drop=ALL", "--ulimit=nofile=1024:1024", "--pids-limit=128", "--memory=512m", "--cpus=1"} {
		if !strings.Contains(args, want) {
			t.Fatalf("容器参数缺少 %q：%s", want, args)
		}
	}
	if strings.Contains(args, "docker.sock") || strings.Contains(args, "-v /") {
		t.Fatalf("容器参数不得包含宿主挂载：%s", args)
	}
}

func TestExecutorRejectsImageOutsideAllowlist(t *testing.T) {
	ex, _ := NewExecutor("/bin/true", []string{"kata"}, []string{"other@sha256:" + strings.Repeat("a", 64)})
	_, err := ex.Create(context.Background(), "sb-1", baseCreate())
	if err == nil {
		t.Fatal("未授权镜像必须拒绝")
	}
}

func TestExecutorRejectsRuncForTask(t *testing.T) {
	ex, _ := NewExecutor("/bin/true", []string{"kata", "runc"}, []string{"registry.example/runner@sha256:" + strings.Repeat("a", 64)})
	req := baseCreate()
	req.Runtime = "runc"
	if _, err := ex.Create(context.Background(), "sb-1", req); err == nil {
		t.Fatal("task 不得使用 runc")
	}
}

func TestExecutorCreateRuncSession(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	docker := writeRecordingDocker(t, dir, argsFile, map[string]string{
		"inspect --format {{.HostConfig.Runtime}}": "runc\n",
	})
	ex, err := NewExecutor(docker, []string{"kata", "runc"}, []string{"registry.example/runner@sha256:" + strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	req := baseCreate()
	req.Type = protocol.SandboxSession
	req.Runtime = "runc"
	if _, err := ex.Create(context.Background(), "sb-1", req); err != nil {
		t.Fatal(err)
	}
	args := readFile(t, argsFile)
	for _, want := range []string{"--runtime=runc", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges"} {
		if !strings.Contains(args, want) {
			t.Fatalf("runc 容器参数缺少 %q：%s", want, args)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run TestExecutor -v`
Expected: FAIL

- [ ] **Step 3: 实现执行器**

`Create` 参数（与现有 Runner 对齐，但 runtime 可配）：

```go
type Executor struct {
	docker          string
	runtimes        map[string]bool
	runtimeInfo     map[string]protocol.RuntimeInfo
	allowlist       map[string]bool
	seccompProfile  string
	apparmorProfile string
}

func NewExecutor(docker string, runtimes []string, imageAllowlist []string) (*Executor, error) {
	allowed := make(map[string]bool, len(runtimes))
	for _, r := range runtimes {
		if r != "kata" && r != "runc" {
			return nil, fmt.Errorf("不支持的 runtime %q", r)
		}
		if allowed[r] {
			return nil, fmt.Errorf("runtime %q 重复", r)
		}
		allowed[r] = true
	}
	if len(allowed) == 0 {
		return nil, errors.New("runtimes 不能为空")
	}
	allow := make(map[string]bool, len(imageAllowlist))
	for _, image := range imageAllowlist {
		allow[image] = true
	}
	if len(allow) == 0 {
		return nil, errors.New("image_allowlist 不能为空")
	}
	return &Executor{docker: docker, runtimes: allowed, runtimeInfo: map[string]protocol.RuntimeInfo{}, allowlist: allow}, nil
}

func (e *Executor) SetRuntimeInfo(name string, info protocol.RuntimeInfo) { e.runtimeInfo[name] = info }
func (e *Executor) allowed(image string) bool                            { return e.allowlist[image] }

func (e *Executor) Create(ctx context.Context, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error) {
	runtime := req.EffectiveRuntime()
	if err := protocol.ValidateRuntime(req.Type, runtime); err != nil {
		return protocol.WorkerCreateResult{}, err
	}
	if !e.runtimes[runtime] {
		return protocol.WorkerCreateResult{}, fmt.Errorf("节点未启用 runtime %q", runtime)
	}
	image := req.ImageRef + "@" + req.ImageDigest
	if !e.allowed(image) {
		return protocol.WorkerCreateResult{}, errors.New("镜像不在 Worker allowlist")
	}
	name := "axivow-sbx-" + sandboxID
	if _, err := e.command(ctx, nil, e.containerArgs(sandboxID, name, image, runtime, req.Resources)...); err != nil {
		return protocol.WorkerCreateResult{}, fmt.Errorf("创建容器失败: %w", err)
	}
	if err := InspectRuntime(ctx, e.docker, name, runtime); err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	containerID, err := e.inspectID(ctx, name) // docker inspect -f '{{.Id}}'
	if err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	return protocol.WorkerCreateResult{ContainerID: containerID, Runtime: e.runtimeInfo[runtime]}, nil
}

func (e *Executor) containerArgs(sandboxID, name, image, runtime string, r protocol.ResourceSpec) []string {
	return []string{
		"run", "-d", "--name", name,
		"--label", "axivow.sandbox=true", "--label", "axivow.sandbox.id=" + sandboxID,
		"--runtime=" + runtime, "--network=none", "--read-only", "--user=1000:1000",
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--ulimit=nofile=1024:1024",
		fmt.Sprintf("--pids-limit=%d", r.PIDs),
		fmt.Sprintf("--memory=%dm", r.MemoryMB),
		fmt.Sprintf("--cpus=%d.%03d", r.CPUMilli/1000, r.CPUMilli%1000),
		"--tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777",
		"--tmpfs=/tmp:rw,nosuid,nodev,size=64m,mode=1777",
		"--workdir=/workspace", image, "sleep", "3600",
	}
}
```

```text
docker run -d --name axivow-sbx-<id> --label axivow.sandbox=true --label axivow.sandbox.id=<id>
  --runtime=<kata|runc> --network=none --read-only --user=1000:1000
  --cap-drop=ALL --security-opt=no-new-privileges
  --security-opt=seccomp=<profile> --security-opt=apparmor=<profile>
  --ulimit=nofile=1024:1024
  --pids-limit=<pids> --memory=<mb>m --cpus=<cpu/1000>
  --tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777
  --tmpfs=/tmp:rw,nosuid,nodev,size=64m,mode=1777
  --workdir=/workspace <image@digest> sleep 3600
```

`runc` 容器仍使用同一套加固参数（只读根、非 root、cap-drop、no-new-privileges、资源限制），只是共享宿主内核；证据中的 runtime 必须如实写 `runc`。

- 创建后立即 `InspectRuntime`；实际 runtime 与请求不一致 → `docker rm -f` + 错误。
- Worker 配置 `seccomp_profile`、`apparmor_profile` 非空时追加 `--security-opt`；为空使用 Docker 默认，并在证据 `RuntimeInfo.Seccomp/AppArmor` 标记 `docker-default`，不得写成已启用自定义策略。

- `Exec`：`docker exec` + 超时；stdout/stderr 各截断 64 KiB，超限 `Truncated=true`。
- `Destroy`：`docker rm -f`，忽略 not found。
- 所有命令 stderr 不得 `io.Discard`，错误信息截断后返回。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/worker -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/executor.go backend/internal/sandbox/worker/executor_test.go backend/internal/sandbox/protocol/types.go
git commit -m "feat(sandbox): add kata task executor"
```

---

### Task 10: Worker HTTP 服务、二进制与配置

**Files:**
- Create: `backend/internal/sandbox/worker/server.go`
- Test: `backend/internal/sandbox/worker/server_test.go`
- Create: `backend/internal/sandbox/worker/register.go`
- Test: `backend/internal/sandbox/worker/register_test.go`
- Create: `backend/cmd/axivow-sandbox-worker/main.go`
- Create: `configs/sandbox-worker.yaml`
- Modify: `Makefile`

**Interfaces:**
- Produces:
  - `worker.NewHandler(logger, executor, evaluator Evaluator, health func(context.Context) (protocol.WorkerStatus, error)) http.Handler`
  - `worker.Evaluator`：`EvaluateInSandbox(ctx context.Context, sandboxID string, task protocol.AssessmentTask) (sandbox.Observation, error)`；`*Harness` 实现该接口。
  - `worker.Register(ctx, client *http.Client, managerURL string, status protocol.WorkerStatus) error`（POST `/internal/v1/workers/register`）
  - 路由：`GET /healthz`、`POST /v1/sandboxes/{id}`、`POST /v1/sandboxes/{id}/exec`、`DELETE /v1/sandboxes/{id}`、`GET /v1/sandboxes/{id}/stats`、`POST /v1/sandboxes/{id}/assessment-tasks`

- [ ] **Step 1: 写失败测试**

```go
func TestWorkerHealthReportsUnavailableWithoutRuntime(t *testing.T) {
	h := NewHandler(nil, nil, nil, func(context.Context) (protocol.WorkerStatus, error) {
		return protocol.WorkerStatus{}, errors.New("no runtime available")
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	res, _ := http.Get(srv.URL + "/healthz")
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("没有可用 runtime 应返回 503，实际 %d", res.StatusCode)
	}
}

type fakeWorkerEvaluator struct{}

func (fakeWorkerEvaluator) EvaluateInSandbox(context.Context, string, protocol.AssessmentTask) (sandbox.Observation, error) {
	return sandbox.Observation{State: "completed", ScenarioID: sandbox.ScenarioID}, nil
}

func TestRegisterPostsWorkerStatus(t *testing.T) {
	var got protocol.WorkerStatus
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/workers/register" {
			t.Fatalf("注册路径 = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	status := protocol.WorkerStatus{ID: "w-1", Address: "https://10.0.0.5:9446", MaxSandboxes: 4}
	if err := Register(context.Background(), srv.Client(), srv.URL, status); err != nil {
		t.Fatal(err)
	}
	if got.ID != "w-1" || got.MaxSandboxes != 4 {
		t.Fatalf("注册内容 = %+v", got)
	}
}

func TestWorkerAssessmentRoute(t *testing.T) {
	h := NewHandler(nil, nil, fakeWorkerEvaluator{}, func(context.Context) (protocol.WorkerStatus, error) {
		return protocol.WorkerStatus{
			State:        "ready",
			Runtime:      protocol.RuntimeInfo{Name: "kata"},
			Runtimes:     map[string]protocol.RuntimeInfo{"kata": {Name: "kata"}},
			Capabilities: []string{"task", "kata"},
		}, nil
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	body := `{"task_id":"task-1","content_hash":"` + strings.Repeat("a", 64) + `","archive":"YQ=="}`
	res, err := http.Post(srv.URL+"/v1/sandboxes/sb-1/assessment-tasks", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("评估路由状态码 = %d", res.StatusCode)
	}
	var obs sandbox.Observation
	if err := json.NewDecoder(res.Body).Decode(&obs); err != nil {
		t.Fatal(err)
	}
	if obs.State != "completed" {
		t.Fatalf("评估状态 = %q", obs.State)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run 'TestWorker|TestRegister' -v`
Expected: FAIL

- [ ] **Step 3: 实现服务与入口**

- Handler 统一 `MaxBytesReader`（评估 72 MiB，其他 1 MiB）与 `DisallowUnknownFields`。

```go
func NewHandler(logger *slog.Logger, executor *Executor, evaluator sandbox.Evaluator,
	health func(context.Context) (protocol.WorkerStatus, error)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		status, err := health(ctx)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "unavailable", "reason": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":           "ready",
			"runtime":          status.Runtime,
			"runtimes":         status.Runtimes,
			"capabilities":     status.Capabilities,
			"max_sandboxes":    status.MaxSandboxes,
			"active_sandboxes": status.ActiveSandboxes,
		})
	})
	mux.HandleFunc("POST /v1/sandboxes/{id}", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.CreateSandboxRequest
		if err := decodeJSON(w, r, 1<<20, &req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if err := protocol.ValidateCreate(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		result, err := executor.Create(r.Context(), r.PathValue("id"), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	})
	mux.HandleFunc("POST /v1/sandboxes/{id}/assessment-tasks", func(w http.ResponseWriter, r *http.Request) {
		var task protocol.AssessmentTask
		if err := decodeJSON(w, r, 72<<20, &task); err != nil {
			http.Error(w, "invalid task", http.StatusBadRequest)
			return
		}
		obs, err := evaluator.EvaluateInSandbox(r.Context(), r.PathValue("id"), task)
		if err != nil {
			http.Error(w, "sandbox evaluation unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, obs)
	})
	return mux
}
```

（`decodeJSON`、`writeJSON` 为本任务内的私有 helper；sandbox id 来自路径参数，由 Manager 在创建数据库记录后传入，Worker 不得自行生成或替换。）
- `healthz`：调用注入的 `health`，5 秒超时；失败 503，返回 `status=unavailable` 与原因；成功 200，返回各 runtime/guest kernel/容量与能力。
- `POST /v1/sandboxes/{id}`：`protocol.ValidateCreate`，`executor.Create`；ID 由 Manager 生成并从路径传入，Worker 不得自行生成或替换。
- `POST /v1/sandboxes/{id}/assessment-tasks`：`protocol.AssessmentTask`，调用 `Evaluator.EvaluateInSandbox(ctx, id, task)`，容器名/标签/镜像都来自该 id 与 task；Worker 不得自行生成或替换 id。

`cmd/axivow-sandbox-worker/main.go` 配置结构：

```go
type configuration struct {
	Listen           string   `yaml:"listen"`
	CertFile         string   `yaml:"cert_file"`
	KeyFile          string   `yaml:"key_file"`
	ClientCAFile     string   `yaml:"client_ca_file"`
	ManagerURL       string   `yaml:"manager_url"`
	AdvertiseURL     string   `yaml:"advertise_url"`
	WorkerID         string   `yaml:"worker_id"`
	HeartbeatSeconds int      `yaml:"heartbeat_seconds"`
	Docker           string   `yaml:"docker"`
	Runtimes         []string `yaml:"runtimes"`
	Image            string   `yaml:"image"`
	ModelsFile       string   `yaml:"models_file"`
	ModelProfile     string   `yaml:"model_profile"`
	Concurrency      int      `yaml:"concurrency"`
	ImageAllowlist   []string `yaml:"image_allowlist"`
}
```

`manager_url`、`advertise_url`、`worker_id` 必填；两者都必须是无用户信息、无查询的 https 地址，`worker_id` 只允许字母、数字、点、下划线和短横线（1–64），在集群内唯一。`heartbeat_seconds` 默认 15，范围 5–60。Worker 用 `client_ca_file` 校验 Manager 证书，用自身 `cert_file`/`key_file` 作为 mTLS 客户端证书；证书需同时包含 `serverAuth` 与 `clientAuth` EKU。

启动顺序（任何一步失败即退出，禁止降级）：

1. `runtime.GOOS == "linux"`；
2. 严格解析 YAML；
3. 对 `runtimes` 中每一项执行 `VerifyRuntime`，至少一项通过；失败项不声明能力，全部失败则退出；
4. `NewExecutor`（校验 `runtimes` 只含 `kata/runc`，且 allowlist 含 `image`）；
5. `modelprovider.NewManager` + `worker.NewHarness(docker, image, profile, models, concurrency, "kata")`（Skill 评估固定 Kata，不受 `runtimes` 影响）；
6. TLS 1.3 + `RequireAndVerifyClientCert` 启动 HTTP 服务（在 goroutine 中）；
7. 立即向 Manager 注册，并每 `heartbeat_seconds` 重发 `WorkerStatus`（`State="ready"`，能力包含已验证的 runtime 名 `kata`/`runc`；仅当 `kata` 验证通过时附带 `task`；`Runtime` 主值 kata 优先、仅 runc 时为 runc，`Runtimes` 含全部已验证项；Phase 2 追加 `session/persistent/egress`）。`ActiveSandboxes` 每次心跳通过 `docker ps --filter label=axivow.sandbox=true --format '{{.ID}}'` 统计当前节点容器数，不使用内存计数器；统计失败保留上次值并记录日志，不伪报 0。注册失败只记录并重试。新节点在首次注册成功前不会被 Manager 调度；已有同 ID 记录的节点仍可接收 Manager 请求。

`runtimes` 必须是 `kata`/`runc` 的非空子集、不可重复；`kata` 缺 KVM 时该项验证失败但 `runc` 仍可用，反之亦然。没有任何可用 runtime 时拒绝启动。`configs/sandbox-worker.yaml` 样例写 `runtimes: ["kata"]`；纯 runc 节点写 `runtimes: ["runc"]`，同时具备 KVM 的节点可写 `["kata", "runc"]`。

`configs/sandbox-worker.yaml` 样例字段与设计文档 11.5 一致（不含真实证书路径），并包含 `manager_url`、`advertise_url`、`worker_id`、`heartbeat_seconds` 与 `runtimes`。

`Makefile` 增加：

```make
build-sandbox-manager:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-sandbox-manager ./backend/cmd/axivow-sandbox-manager

build-sandbox-worker:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-sandbox-worker ./backend/cmd/axivow-sandbox-worker
```

并把两个目标加入 `build` 依赖。

- [ ] **Step 4: 运行测试与构建**

Run: `go test ./backend/internal/sandbox/worker -v`
Run: `make build-sandbox-worker`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/server.go backend/internal/sandbox/worker/server_test.go backend/internal/sandbox/worker/register.go backend/internal/sandbox/worker/register_test.go backend/cmd/axivow-sandbox-worker/main.go configs/sandbox-worker.yaml Makefile
git commit -m "feat(sandbox): add worker server, binary and config"
```

---

### Task 11: Manager 二进制、配置与 schema 校验

**Files:**
- Create: `backend/cmd/axivow-sandbox-manager/main.go`
- Create: `configs/sandbox-manager.yaml`
- Test: `backend/cmd/axivow-sandbox-manager/config_test.go`

**Interfaces:**
- 配置字段：`listen/cert_file/key_file/client_ca_file`、`database.{host,port,name,user,password_file,ssl_mode}`、`worker_client_timeout_seconds`、`scheduling.{max_sandboxes_per_org,reconcile_interval_seconds}`、`retention.{execution_days,network_days,lifecycle_days}`

- [ ] **Step 1: 写失败测试**

```go
func TestConfigurationStrict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yaml")
	os.WriteFile(path, []byte("listen: \"127.0.0.1:9445\"\nunknown_field: true\n"), 0o600)
	if _, err := loadConfiguration(path); err == nil {
		t.Fatal("未知字段必须导致加载失败")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/cmd/axivow-sandbox-manager -v`
Expected: FAIL

- [ ] **Step 3: 实现入口**

- `loadConfiguration` 使用 `yaml.NewDecoder` + `KnownFields(true)`，并拒绝多文档。
- 校验：listen、TLS 文件、数据库、`worker_client_timeout_seconds`（10–120，默认 30）、`reconcile_interval_seconds` 5–300、`max_sandboxes_per_org` 1–1000；不再要求配置静态 Worker 列表。
- 读取 `password_file`（0600），构造 `postgres.Config`，`postgres.New`（**不调用 Migrate**）。
- 启动时：

```go
var ok bool
if err := store.Pool().QueryRow(ctx, "SELECT to_regclass('sandbox.sandboxes') IS NOT NULL").Scan(&ok); err != nil {
	return err
}
if !ok {
	return errors.New("sandbox schema 未迁移；先启动 Backend API 或 Worker 应用迁移")
}
```

- 用 `cert_file`/`key_file` 作为访问 Worker 的 mTLS 客户端证书，`client_ca_file` 校验 Worker 服务端；该文件是内部 CA bundle，同时包含 Backend 与 Worker 客户端 CA。内部证书必须包含 `serverAuth` 与 `clientAuth` EKU，否则同一身份不能既监听又被调用。构造 `manager.NewHTTPWorkerPool(manager.WorkerTLSConfig{...})`。
- 启动时读取 `store.ListWorkers(ctx)`，对每条有 `address` 的记录调用 `pool.Upsert`，恢复 Manager 重启前的节点；池允许为空，等待 Worker 注册。
- 构造 `manager.NewService`、`manager.NewServer`，启动 `Reconcile` 循环（每 `reconcile_interval_seconds`）。Worker 每 15 秒调用 `/internal/v1/workers/register` 上报心跳，不需要 Manager 主动轮询。
- `configs/sandbox-manager.yaml` 提供完整样例与注释（无真实密钥），包含 `worker_client_timeout_seconds`，不含静态 `workers[]`。

- [ ] **Step 4: 运行测试与构建**

Run: `go test ./backend/cmd/axivow-sandbox-manager -v`
Run: `make build-sandbox-manager`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/cmd/axivow-sandbox-manager configs/sandbox-manager.yaml
git commit -m "feat(sandbox): add manager binary, config and schema check"
```

---

### Task 12: Backend 统一使用 Manager 执行评估

**Files:**
- Create: `backend/internal/sandbox/managerclient.go`
- Test: `backend/internal/sandbox/managerclient_test.go`
- Create: `backend/internal/sandbox/revision.go`
- Test: `backend/internal/sandbox/revision_test.go`
- Delete: `backend/internal/sandbox/client.go`、`client_test.go`
- Modify: `backend/internal/sandbox/types.go`（`Evaluator.Evaluate` 增加 `organizationID` 参数）
- Modify: `backend/internal/app/api.go:850-890`（装配 Manager 客户端并注入评估 Worker）
- Modify: `backend/internal/app/api.go:431-475`（把 Manager 客户端注入 HTTP Options）
- Modify: `backend/internal/jobs/sandbox_worker.go:243`（改为 `w.runner.Evaluate(runCtx, task.OrganizationID, task.ID, task.ContentHash, task.Attempt, archive)`；`task.ID` 是 `sandbox_tasks` 行 ID，评估标识不再使用 harness 容器名）
- Modify: `backend/internal/jobs/sandbox_worker_test.go`（fake evaluator 签名）

**Interfaces:**
- Produces:
  - `sandbox.NewManagerClient(cfg ManagerClientConfig) (*ManagerClient, error)`
  - `(*ManagerClient).Evaluate(ctx, organizationID, taskID, hash string, attempt int, archive []byte) (Observation, error)`（实现 `sandbox.Evaluator`；从配置填充 `AssessmentTask.ImageRef/ImageDigest`，并把 `Attempt` 原样传给 Manager，不得依赖 Manager 猜测镜像或尝试序号）
  - `(*ManagerClient).ListSandboxes/GetSandbox/DeleteSandbox/ListWorkers`（供控制台 API）
  - `(*ManagerClient).ListExecutions/ListEvents/GetExecutionLogs`（供控制台详情页）

- [ ] **Step 1: 写失败测试**

```go
func TestManagerClientEvaluate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/assessment-tasks" {
			t.Fatalf("路径错误: %s", r.URL.Path)
		}
		var task protocol.AssessmentTask
		json.NewDecoder(r.Body).Decode(&task)
		if task.OrganizationID != "org-1" || task.ImageDigest == "" || task.Attempt != 1 {
			t.Fatalf("评估任务缺少组织、镜像或尝试序号: %+v", task)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "assessment-run-task-1-1" {
			t.Fatalf("Idempotency-Key 错误: %q", got)
		}
		json.NewEncoder(w).Encode(Observation{State: "completed", ScenarioID: ScenarioID, ContentHash: task.ContentHash})
	}))
	defer srv.Close()
	c := &ManagerClient{endpoint: srv.URL, http: srv.Client(), evalImageRef: "registry.example/eval", evalImageDigest: "sha256:" + strings.Repeat("a", 64)}
	obs, err := c.Evaluate(context.Background(), "org-1", "task-1", strings.Repeat("a", 64), 1, []byte("archive"))
	if err != nil || obs.State != "completed" {
		t.Fatalf("评估失败: %+v %v", obs, err)
	}
}

func TestManagerClientRejectsBadURL(t *testing.T) {
	if _, err := NewManagerClient(ManagerClientConfig{URL: "http://x"}); err == nil {
		t.Fatal("非 https 必须拒绝")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox -run TestManagerClient -v`
Expected: FAIL

- [ ] **Step 3: 实现客户端**

- `ManagerClientConfig` 在 sandbox 包定义：`URL/CAFile/CertFile/KeyFile/Timeout/EvalImageRef/EvalImageDigest`。
- `sandbox/types.go` 的 `Evaluator` 接口同步改为 `Evaluate(ctx context.Context, organizationID, taskID, contentHash string, attempt int, archive []byte) (Observation, error)`；`ManagerClient`、`jobs.SandboxWorker` 与测试 fake 一起更新，组织 ID 不得为空、attempt 不得小于 1。
- TLS 1.3、CA、客户端证书、禁重定向，与现有 `NewClient` 一致。
- `Evaluate` 把错误分类为 `ErrUnavailable/ErrBusy/ErrInvalidResult` 沿用现有语义；429 → `ErrBusy` 仍由 Worker 快速重试；Manager 返回 409 `assessment_conflict` → `ErrInvalidResult`（同一 attempt 的并发/残留冲突，按普通失败计次；下一次领取会递增 attempt 后重新执行）；请求体带 `image_ref`、`image_digest`、`attempt`，请求头 `Idempotency-Key: assessment-run-<taskID>-<attempt>`，与 Manager 内部幂等键一致。

- [ ] **Step 4: 装配**

把构造提取为 `func newSandboxManagerClient(cfg *config.Config) (*sandbox.ManagerClient, error)`，本任务只接评估链路；它必须把 `cfg.Sandbox.Manager` 与 `cfg.Sandbox.EvalImageRef/EvalImageDigest` 一并传入 `sandbox.ManagerClientConfig`：

```go
var runner sandbox.Evaluator
if cfg.Sandbox.Manager.URL != "" {
	client, err := newSandboxManagerClient(cfg)
	if err != nil {
		return err
	}
	runner = client
}
```

- Manager URL 为空表示沙箱能力未启用，不启动评估 Worker；这不是回退到旧 Runner，旧路径已删除。
- 不存在 legacy 分支：配置了 Manager 但客户端构造失败时直接终止启动，不得退回旧 Runner。
- `jobs.SandboxWorker` 保留为 Backend 评估队列消费者，但其 `runner` 固定注入 `ManagerClient`；执行仍在 Manager/Worker 的 Kata 环境完成。
- 控制台 API 的 Manager 客户端由 Task 13 复用 `newSandboxManagerClient` 注入 `httptransport.Options.Sandboxes`；本任务不提前引用尚未定义的 `SandboxAPI`。
- 删除 `client.go` 前，把 `DefaultEvalRevision` 与 `EvalRevisionValue` 迁到 `backend/internal/sandbox/revision.go`，避免 `transport/http/assessments.go` 失去依赖；`revision_test.go` 覆盖空值回退 `"1"` 与显式值。
- 装配完成后删除旧 `sandbox.Client`、`ClientConfig` 与对应测试；执行 `grep -rn "sandbox.NewClient\|sandbox.ClientConfig" backend configs` 结果必须为空。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/sandbox -run TestManagerClient -v`
Run: `go test ./backend/internal/app -v`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add backend/internal/sandbox/managerclient.go backend/internal/sandbox/managerclient_test.go backend/internal/sandbox/revision.go backend/internal/sandbox/revision_test.go backend/internal/sandbox/types.go backend/internal/app/api.go backend/internal/jobs/sandbox_worker.go backend/internal/jobs/sandbox_worker_test.go
git add -u backend/internal/sandbox/client.go backend/internal/sandbox/client_test.go
git commit -m "feat(sandbox): route assessment through manager only"
```

---

### Task 13: 控制台 Sandbox 只读 API 与 OpenAPI

**Files:**
- Create: `backend/internal/transport/http/sandboxes.go`
- Test: `backend/internal/transport/http/sandboxes_test.go`
- Modify: `backend/internal/transport/http/router.go`（Options/字段/路由）
- Modify: `backend/internal/app/api.go`（复用 `newSandboxManagerClient` 注入 `Options.Sandboxes`）
- Modify: `api/openapi/axivow.yaml`

**Interfaces:**
- Produces:
  - `httptransport.SandboxAPI` 接口：
    ```go
    type SandboxAPI interface {
        ListSandboxes(ctx context.Context, orgID string, f protocol.SandboxFilter) ([]protocol.Sandbox, error)
        GetSandbox(ctx context.Context, orgID, id string) (protocol.Sandbox, error)
        DeleteSandbox(ctx context.Context, orgID, id, reason string) error
        ListWorkers(ctx context.Context) ([]protocol.WorkerStatus, error)
        ListExecutions(ctx context.Context, orgID, sandboxID string, limit int) ([]protocol.Execution, error)
        ListEvents(ctx context.Context, orgID, sandboxID string, limit int) ([]protocol.LifecycleEvent, error)
        GetExecutionLogs(ctx context.Context, orgID, sandboxID, executionID string) (protocol.Execution, error)
    }
    ```
  - 路由：`GET /api/v1/sandboxes`、`GET /api/v1/sandboxes/{id}`、`DELETE /api/v1/sandboxes/{id}`、`GET /api/v1/sandboxes/{id}/executions`、`GET /api/v1/sandboxes/{id}/events`、`GET /api/v1/sandboxes/{id}/logs`、`GET /api/v1/sandbox-workers`

- [ ] **Step 1: 写失败测试**

```go
func TestSandboxRoutesRequireAuthentication(t *testing.T) {
	_, store, _ := newTestServer(t)
	handler := newSandboxRouter(store, &fakeSandboxAPI{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证请求应返回 401，实际 %d", rec.Code)
	}
}

type fakeSandboxAPI struct {
	gotOrg    string
	sandboxes []protocol.Sandbox
}

func (f *fakeSandboxAPI) ListSandboxes(_ context.Context, orgID string, _ protocol.SandboxFilter) ([]protocol.Sandbox, error) {
	f.gotOrg = orgID
	return f.sandboxes, nil
}
func (f *fakeSandboxAPI) GetSandbox(_ context.Context, orgID, id string) (protocol.Sandbox, error) {
	return protocol.Sandbox{ID: id, OrganizationID: orgID}, nil
}
func (f *fakeSandboxAPI) DeleteSandbox(context.Context, string, string, string) error { return nil }
func (f *fakeSandboxAPI) ListWorkers(context.Context) ([]protocol.WorkerStatus, error) {
	return nil, nil
}
func (f *fakeSandboxAPI) ListExecutions(context.Context, string, string, int) ([]protocol.Execution, error) {
	return []protocol.Execution{{ID: "ex-1", SandboxID: "sb-1", ArgvSummary: "assessment harness"}}, nil
}
func (f *fakeSandboxAPI) ListEvents(context.Context, string, string, int) ([]protocol.LifecycleEvent, error) {
	return []protocol.LifecycleEvent{{Event: "running", SandboxID: "sb-1"}}, nil
}
func (f *fakeSandboxAPI) GetExecutionLogs(context.Context, string, string, string) (protocol.Execution, error) {
	return protocol.Execution{ID: "ex-1", StdoutSummary: "[redacted] completed"}, nil
}

func newSandboxRouter(store *postgres.Store, api SandboxAPI) http.Handler {
	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		Sandboxes:           api,
		SessionIdle:         30 * time.Minute,
		SessionAbsolute:     12 * time.Hour,
		EnrollmentTTL:       15 * time.Minute,
		SkillUploadMaxBytes: 50 << 20,
		LoginMaxFailures:    5,
		LoginFailureWindow:  10 * time.Minute,
		LoginLockDuration:   15 * time.Minute,
	})
}

func TestListSandboxesPassesOrganization(t *testing.T) {
	_, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "sbx-analyst", identity.RoleSecurityAnalyst)
	api := &fakeSandboxAPI{sandboxes: []protocol.Sandbox{{
		ID: "sb-1", OrganizationID: assessmentSettingsOrgID, State: protocol.StateRunning,
	}}}
	handler := newSandboxRouter(store, api)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "sbx-analyst")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []protocol.Sandbox `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if api.gotOrg != assessmentSettingsOrgID || len(body.Items) != 1 || body.Items[0].ID != "sb-1" {
		t.Fatalf("组织过滤错误: org=%q items=%+v", api.gotOrg, body.Items)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/transport/http -run TestSandboxRoutes -v`
Expected: FAIL

- [ ] **Step 3: 实现 handler 与路由**

- `Options.Sandboxes SandboxAPI`；`server.sandboxes SandboxAPI`。
- `backend/internal/app/api.go` 在 `cfg.Sandbox.Manager.URL != ""` 时复用 Task 12 的 `newSandboxManagerClient(cfg)`，把返回的客户端传入 `httptransport.Options.Sandboxes`；未配置 Manager 时保持 nil（路由返回 503），Worker 装配不传。
- `Sandboxes == nil` 时路由仍注册，返回 `503 sandbox_manager_unavailable`。
- `GET /api/v1/sandboxes`：cursor 分页（`before` 时间戳 + `limit`，默认 50、上限 200）、过滤 `type/state/worker`；返回 `{items, next_cursor}`。
- `GET /api/v1/sandboxes/{id}/executions`：默认 50、上限 200；返回脱敏后的命令/评估记录。
- `GET /api/v1/sandboxes/{id}/events`：按时间正序返回生命周期事件，用于进度时间线。
- `GET /api/v1/sandboxes/{id}/logs?execution_id=`：返回单条 execution 的有界 stdout/stderr 摘要；缺少 `execution_id` 返回 400，不存在返回 404 `execution_not_found`。
- `GET /{id}`：404 `sandbox_not_found`。
- `DELETE /{id}`：body `{"reason": "..."}`，必填 1–200 字符；写 `sandbox.delete` 审计；返回 202。
- `GET /api/v1/sandbox-workers`：只返回节点摘要（不含证书指纹等敏感字段）。

- [ ] **Step 4: 更新 OpenAPI**

在 `api/openapi/axivow.yaml` 增加七条路径（列表、详情、执行记录、生命周期、日志、删除、Worker 列表）与 schema：`Sandbox`、`SandboxList`、`SandboxExecution`、`SandboxLifecycleEvent`、`SandboxWorker`、`DeleteSandboxRequest`；`Sandbox` 只要求通用字段（含可选 `labels`），不得把 Skill/Assessment 字段设为必填；错误响应沿用现有格式；权限说明写入描述。`npm run openapi` 不用于本文件（手写服务层）。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/transport/http -run TestSandbox -v`
Run: `go test ./backend/...`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add backend/internal/transport/http/sandboxes.go backend/internal/transport/http/sandboxes_test.go backend/internal/transport/http/router.go backend/internal/app/api.go api/openapi/axivow.yaml
git commit -m "feat(sandbox): expose read-only sandbox console API"
```

---

### Task 14: 前端 Sandbox 服务层与任务列表

**Files:**
- Create: `frontend/src/services/axivow/sandboxes.ts`
- Create: `frontend/src/pages/sandboxes/presentation.ts`
- Test: `frontend/src/pages/sandboxes/presentation.test.ts`
- Create: `frontend/src/pages/sandboxes/index.tsx`
- Modify: `frontend/config/routes.ts`
- Modify: `frontend/src/access.ts`
- Modify: `frontend/src/locales/zh-CN/menu.ts`、`frontend/src/locales/en-US/menu.ts`

**Interfaces:**
- Produces 服务函数：`listSandboxes/getSandbox/listExecutions/listEvents/getExecutionLogs/deleteSandbox/listSandboxWorkers`
- Produces 展示 helper：`sandboxStateMeta(state)`、`sandboxProgressIndex(state)`、`formatDuration(ms)`

- [ ] **Step 1: 写失败测试**

`frontend/src/pages/sandboxes/presentation.test.ts`：

```ts
import { describe, expect, it } from 'vitest';
import { formatDuration, sandboxProgressIndex, sandboxStateMeta } from './presentation';

describe('sandbox presentation', () => {
  it('maps running state to step 3 and a success tag', () => {
    expect(sandboxProgressIndex('running')).toBe(3);
    expect(sandboxStateMeta('running').color).toBe('processing');
  });

  it('keeps failed state on the running step with an error tag', () => {
    expect(sandboxProgressIndex('failed')).toBe(3);
    expect(sandboxStateMeta('failed').color).toBe('error');
  });

  it('formats bounded durations', () => {
    expect(formatDuration(0)).toBe('0s');
    expect(formatDuration(65_000)).toBe('1m 5s');
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/pages/sandboxes/presentation.test.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现服务层与 helper**

`frontend/src/services/axivow/sandboxes.ts`：

```ts
import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';

export type SandboxType = 'task' | 'session' | 'persistent';
export interface Sandbox {
  id: string;
  organization_id: string;
  type: SandboxType;
  state: string;
  runtime: string;
  worker_id: string;
  image_ref: string;
  image_digest: string;
  guest_kernel: string;
  failure_reason: string;
  resources: { profile: string; cpu_milli: number; memory_mb: number; pids: number; disk_mb: number; timeout_seconds: number };
  labels?: Record<string, string>;
  created_at: string;
  started_at?: string;
  expires_at?: string;
  stopped_at?: string;
}
export interface Execution {
  id: string;
  sandbox_id: string;
  argv_summary: string;
  exit_code: number;
  stdout_summary: string;
  stderr_summary: string;
  truncated: boolean;
  started_at: string;
  ended_at?: string;
}
export interface LifecycleEvent {
  sandbox_id: string;
  event: string;
  actor: string;
  reason: string;
  detail?: Record<string, unknown>;
}
export interface SandboxWorker {
  id: string;
  node_name: string;
  state: string;
  runtime: { name: string; guest_kernel: string; kvm: boolean };
  runtimes?: Record<string, { name: string; guest_kernel: string; kvm: boolean; kata_version?: string }>;
  capabilities?: string[];
  max_sandboxes: number;
  active_sandboxes: number;
  last_heartbeat_at: string;
}

export const listSandboxes = (params: Record<string, string | number | undefined>) =>
  request<{ items: Sandbox[]; next_cursor?: string }>('/api/v1/sandboxes', { params });
export const getSandbox = (id: string) =>
  request<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(id)}`);
export const listExecutions = (id: string, limit = 50) =>
  request<{ items: Execution[] }>(`/api/v1/sandboxes/${encodeURIComponent(id)}/executions`, { params: { limit } });
export const listEvents = (id: string, limit = 100) =>
  request<{ items: LifecycleEvent[] }>(`/api/v1/sandboxes/${encodeURIComponent(id)}/events`, { params: { limit } });
export const getExecutionLogs = (id: string, executionId: string) =>
  request<Execution>(`/api/v1/sandboxes/${encodeURIComponent(id)}/logs`, { params: { execution_id: executionId } });
export async function deleteSandbox(id: string, reason: string) {
  return request<void>(`/api/v1/sandboxes/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: await mutationHeaders(),
    data: { reason },
  });
}
export const listSandboxWorkers = () =>
  request<{ items: SandboxWorker[] }>('/api/v1/sandbox-workers');
```

`presentation.ts`：

```ts
const states: Record<string, { label: string; color: string; step: number }> = {
  requested: { label: '已请求', color: 'default', step: 0 },
  scheduled: { label: '已调度', color: 'processing', step: 1 },
  creating: { label: '创建中', color: 'processing', step: 2 },
  running: { label: '运行中', color: 'processing', step: 3 },
  completed: { label: '已完成', color: 'success', step: 4 },
  failed: { label: '失败', color: 'error', step: 3 },
  timed_out: { label: '超时', color: 'warning', step: 3 },
  cancelled: { label: '已取消', color: 'default', step: 3 },
  destroying: { label: '销毁中', color: 'processing', step: 4 },
  destroyed: { label: '已销毁', color: 'default', step: 4 },
  degraded: { label: '降级', color: 'warning', step: 3 },
};

const typeLabels: Record<string, string> = {
  task: '任务',
  session: '会话',
  persistent: '持久',
};

export function sandboxStateMeta(state: string) {
  return states[state] ?? { label: state || '未知', color: 'default', step: 0 };
}
export const sandboxProgressIndex = (state: string) => sandboxStateMeta(state).step;
export const sandboxTypeLabel = (type: string) => typeLabels[type] ?? type;

export function formatDuration(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return minutes > 0 ? `${minutes}m ${rest}s` : `${rest}s`;
}
```

- [ ] **Step 4: 实现列表页**

`frontend/src/pages/sandboxes/index.tsx` 使用 antd `Table`、`PageHeading`、`StatusTag`（或现有 Tag 方案）：

```tsx
import { PageHeading } from '@/components/SecurityPage';
import { listSandboxes, type Sandbox } from '@/services/axivow/sandboxes';
import { CloudServerOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Table, Tag } from 'antd';
import { sandboxStateMeta, sandboxTypeLabel } from './presentation';

export default function SandboxesPage() {
  const { data, isLoading } = useQuery({
    queryKey: ['sandboxes'],
    queryFn: () => listSandboxes({ limit: 50 }),
    refetchInterval: () => (document.visibilityState === 'visible' ? 5000 : false),
  });
  return (
    <>
      <PageHeading
        icon={<CloudServerOutlined />}
        title="Sandbox"
        subtitle="Kata 隔离执行环境与任务进度"
      />
      <Table<Sandbox>
        rowKey="id"
        loading={isLoading}
        dataSource={data?.items ?? []}
        pagination={false}
        columns={[
          { title: 'ID', dataIndex: 'id', render: (v) => v.slice(0, 8) },
          { title: '类型', dataIndex: 'type', render: (v) => sandboxTypeLabel(v) },
          { title: 'Runtime', dataIndex: 'runtime' },
          { title: '状态', dataIndex: 'state', render: (v) => {
              const meta = sandboxStateMeta(v);
              return <Tag color={meta.color}>{meta.label}</Tag>;
            } },
          { title: 'Worker', dataIndex: 'worker_id' },
          { title: '标签', dataIndex: 'labels', render: (labels?: Record<string, string>) =>
              labels && Object.keys(labels).length > 0
                ? Object.entries(labels).map(([k, v]) => <Tag key={k}>{`${k}=${v}`}</Tag>)
                : '-' },
          { title: '创建时间', dataIndex: 'created_at' },
        ]}
      />
    </>
  );
}
```

（数据请求使用项目既有 TanStack Query；不得新增 ahooks/SWR 依赖。）

- [ ] **Step 5: 路由、权限与文案**

`access.ts` 增加：

```ts
canSandboxesRead: currentUser.permissions?.includes('sandboxes:read') ?? false,
canSandboxesManage: currentUser.permissions?.includes('sandboxes:manage') ?? false,
```

`routes.ts` 增加：

```ts
{
  path: '/sandboxes',
  name: 'sandbox',
  icon: 'cluster',
  access: 'canSandboxesRead',
  routes: [
    { path: '/sandboxes', component: './sandboxes' },
    { path: '/sandboxes/:id', component: './sandboxes/detail', hideInMenu: true },
  ],
},
```

`menu.ts` 增加 `menu.sandbox` 与 `menu.sandbox.list` 的中英文案。

- [ ] **Step 6: 验证**

Run: `cd frontend && npm test -- src/pages/sandboxes/presentation.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add frontend/src/services/axivow/sandboxes.ts frontend/src/pages/sandboxes frontend/config/routes.ts frontend/src/access.ts frontend/src/locales/zh-CN/menu.ts frontend/src/locales/en-US/menu.ts
git commit -m "feat(console): add sandbox list page and service"
```

---

### Task 15: 前端 Sandbox 详情（进度、执行日志、生命周期）

**Files:**
- Create: `frontend/src/pages/sandboxes/detail/index.tsx`
- Create: `frontend/src/pages/sandboxes/detail/logs.ts`
- Test: `frontend/src/pages/sandboxes/detail/logs.test.ts`

**Interfaces:**
- Consumes: Task 14 的服务函数与 `sandboxProgressIndex`
- Produces: `executionLogText(execution)`（合并 stdout/stderr、标注截断）

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import { executionLogText } from './logs';

describe('executionLogText', () => {
  it('joins bounded stdout and stderr with truncation marker', () => {
    const text = executionLogText({
      id: 'ex-1', sandbox_id: 'sb-1', argv_summary: '', exit_code: 1,
      stdout_summary: 'out', stderr_summary: 'err', truncated: true,
      started_at: '', ended_at: '',
    });
    expect(text).toContain('out');
    expect(text).toContain('err');
    expect(text).toContain('截断');
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/pages/sandboxes/detail/logs.test.ts`
Expected: FAIL

- [ ] **Step 3: 实现详情页**

页面结构：

- `PageHeading`：Sandbox 短 ID、类型、Runtime、状态 Tag、刷新。
- `Steps`：已请求 → 已调度 → 创建中 → 运行中 → 完成/失败；`current` 由 `sandboxProgressIndex(state)` 决定，失败/超时显示 `status="error"`。
- `Descriptions`：Runtime、Worker、内核（Kata Guest / runc 宿主）、镜像 digest、资源档位、标签、创建/启动/到期时间、失败原因。
- `Tabs`：
  - 执行记录：`Table` 显示 `argv_summary`、退出码、耗时、截断标记；点击行打开日志 `Drawer`。
  - 日志：`Drawer` 调 `getExecutionLogs`，展示 `executionLogText` 结果；空态明确"无可用日志"。
  - 生命周期：`Timeline` 渲染 `listEvents`。
- 运行中每 2.5 秒轮询 Sandbox + 执行记录；`visibilityState !== 'visible'` 时暂停。

`logs.ts`：

```ts
import type { Execution } from '@/services/axivow/sandboxes';

export function executionLogText(execution: Execution) {
  const parts = [execution.stdout_summary, execution.stderr_summary].filter(Boolean);
  const body = parts.length > 0 ? parts.join('\n') : '无可用日志';
  return execution.truncated ? `${body}\n\n[日志已截断]` : body;
}
```

- [ ] **Step 4: 验证**

Run: `cd frontend && npm test -- src/pages/sandboxes/detail/logs.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/src/pages/sandboxes/detail
git commit -m "feat(console): add sandbox detail with progress and logs"
```

---

### Task 16: 节点前置检查、Kata 安装与部署文档

**Files:**
- Create: `scripts/sandbox-node-preflight.sh`
- Create: `deployments/sandbox-node/daemon.json.example`
- Create: `deployments/sandbox-node/install-kata.sh`
- Create: `deployments/sandbox-node/axivow-sandbox-worker.service`
- Create: `deployments/sandbox-node/README.md`
- Create: `docs/operations/sandbox-runtime.md`
- Modify: `docs/architecture/deployment.md`（新增 Sandbox Runtime 部署段，链接新文档）

**Interfaces:**
- 脚本输出 JSON 到 stdout；不可用时非零退出；任何缺项不得静默降级。
- `scripts/sandbox-node-preflight.sh` 接受 `--profile kata|runc|all`（默认 `kata`）：`kata` 检查 `/dev/kvm`、Kata/QEMU；`runc` 跳过这些项，只要求 Docker 与 `runc` 注册；`all` 两者都要求。

- [ ] **Step 1: 写前置检查脚本**

`scripts/sandbox-node-preflight.sh` 至少检查并输出：

```bash
#!/usr/bin/env bash
set -euo pipefail

profile=kata
while [[ $# -gt 0 ]]; do
  case "$1" in
    --profile) profile="${2:?--profile 需要 kata|runc|all}"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
case "$profile" in kata|runc|all) ;; *) echo "invalid profile: $profile" >&2; exit 2 ;; esac
need_kata=1; need_runc=1
[[ "$profile" == "runc" ]] && need_kata=0
[[ "$profile" == "kata" ]] && need_runc=0

fail=0
json='{}'
add() { json=$(printf '%s' "$json" | jq --arg k "$1" --arg v "$2" '. + {($k): $v}'); }

add profile "$profile"
arch=$(uname -m); add arch "$arch"
kernel=$(uname -r); add kernel "$kernel"
if [[ "$need_kata" -eq 1 ]]; then
  [[ -e /dev/kvm ]] && add kvm present || { add kvm missing; fail=1; }
  if [[ "$arch" == "x86_64" ]]; then
    grep -qE 'vmx|svm' /proc/cpuinfo && add virt_cpu yes || { add virt_cpu no; fail=1; }
    [[ -r /sys/module/kvm_intel/parameters/nested ]] && add nested "$(cat /sys/module/kvm_intel/parameters/nested)"
  fi
fi
docker_ver=$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)
[[ -n "$docker_ver" ]] && add docker "$docker_ver" || { add docker missing; fail=1; }
runtimes=$(docker info --format '{{json .Runtimes}}' 2>/dev/null || true)
if [[ "$need_kata" -eq 1 ]]; then
  echo "$runtimes" | jq -e 'has("kata")' >/dev/null 2>&1 && add kata_runtime registered || { add kata_runtime missing; fail=1; }
  case "$arch" in
    x86_64) qemu_bin=qemu-system-x86_64 ;;
    aarch64|arm64) qemu_bin=qemu-system-aarch64 ;;
    *) qemu_bin="" ;;
  esac
  kata_ver=$(/opt/kata/bin/kata-runtime --version 2>/dev/null | head -1 || true)
  [[ -n "$kata_ver" ]] && add kata "$kata_ver" || { add kata missing; fail=1; }
  qemu_ver=$([[ -n "$qemu_bin" ]] && "$qemu_bin" --version 2>/dev/null | head -1 || true)
  [[ -n "$qemu_ver" ]] && add qemu "$qemu_ver" || { add qemu missing; fail=1; }
fi
if [[ "$need_runc" -eq 1 ]]; then
  echo "$runtimes" | jq -e 'has("runc")' >/dev/null 2>&1 && add runc_runtime registered || { add runc_runtime missing; fail=1; }
fi
kb=$(df -Pk /var/lib | awk 'NR==2 {print $4}')
add disk_free_kb "$kb"
[[ "$kb" -ge 20971520 ]] || fail=1
timedatectl show -p NTPSynchronized --value 2>/dev/null | grep -q yes && add ntp synced || add ntp unknown
echo "$json"
exit "$fail"
```

（脚本依赖 `jq`；在 README 中声明。若仓库规范不允许新增依赖，可用纯 shell 拼接 JSON，但必须在脚本内自包含。`--profile runc` 跳过 KVM/QEMU/Kata 项，只断言 Docker 与 `runc` 注册；`--profile all` 两组都检查；缺失项一律计入非零退出，不降级。）

- [ ] **Step 2: Kata 安装脚本与 daemon 配置**

- `install-kata.sh`：仅 Kata profile 需要；仅支持显式传入 Kata 版本与校验和；下载官方 release、校验、安装；不覆盖已有 `daemon.json`，使用 `jq` 合并 `runtimes.kata`；重启 Docker；运行 smoke test：

```bash
docker run --rm --runtime kata busybox:1.36 uname -r
# 断言输出与 uname -r 不同
```

- `daemon.json.example` 使用 Kata 官方文档的 `runtimeType` 写法（Docker 26+）：

```json
{
  "runtimes": {
    "kata": {
      "runtimeType": "/opt/kata/runtime-rs/bin/containerd-shim-kata-v2",
      "options": {
        "ConfigPath": "/opt/kata/share/defaults/kata-containers/runtime-rs/configuration-qemu-runtime-rs.toml"
      }
    }
  }
}
```

注释说明：旧 Docker 可能使用 `path`；安装脚本必须按实际版本选择并验证，不能假设一致。

- [ ] **Step 3: systemd 与文档**

`axivow-sandbox-worker.service`：

```ini
[Unit]
Description=Axivow Sandbox Worker
After=network-online.target docker.service
Requires=docker.service

[Service]
Type=simple
# Worker 需要 Docker 控制与 XFS project quota/chown；节点必须专用，容器内仍以 1000:1000 运行。
User=root
ExecStart=/usr/local/bin/axivow-sandbox-worker --config /etc/axivow/sandbox-worker.yaml
Restart=on-failure
RestartSec=5s
LimitNOFILE=65536
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
```

同一 unit 同时用于 Kata 与 runc 节点；能力由 `/etc/axivow/sandbox-worker.yaml` 的 `runtimes` 决定，Unit 名称与描述不区分 profile。

`deployments/sandbox-node/README.md` 必须写清两类节点流程：Kata 节点 `preflight --profile kata` → `install-kata.sh` → 配置 `runtimes: ["kata"]`；runc 节点 `preflight --profile runc` → 跳过 Kata 安装 → 配置 `runtimes: ["runc"]`；混合节点用 `--profile all` 与 `["kata","runc"]`。

`docs/operations/sandbox-runtime.md` 覆盖：节点准备（Kata/runc 两类 profile）、Kata 安装与验证（仅 Kata）、Worker 安装、Manager 部署、健康检查、指标、日志、故障处理、清理、回滚到上一发布版本、横向扩容、未执行验收项清单。

节点准备在交付阶段完成：Kata 节点加入集群前完成 Docker + Kata + `/dev/kvm` 校验；runc 节点只需 Docker + `runc` 注册，无需 KVM。Worker 启动时只复核，不在首次任务时安装或切换 runtime。扩容时按同一流程新增对应 profile 的节点并注册能力，不修改 Manager 或 Backend 配置。

- [ ] **Step 4: 验证脚本语法与构建**

Run: `bash -n scripts/sandbox-node-preflight.sh deployments/sandbox-node/install-kata.sh`
Run: `make build-sandbox-manager build-sandbox-worker`
Expected: PASS（无 KVM 节点，不执行安装）

- [ ] **Step 5: 提交**

```bash
git add scripts/sandbox-node-preflight.sh deployments/sandbox-node docs/operations/sandbox-runtime.md docs/architecture/deployment.md
git commit -m "docs(sandbox): add sandbox node preflight, kata install and runbook"
```

---

### Task 17: Phase 1 验证门禁

**Files:**
- Create: `docs/architecture/sandbox-runtime-phase-1-status.md`

- [ ] **Step 1: 运行完整验证**

Run:

```bash
find backend -name '*.go' -print0 | xargs -0 gofmt -l | tee /tmp/axivow-gofmt.txt
test ! -s /tmp/axivow-gofmt.txt
go vet ./backend/...
go test ./backend/internal/sandbox/... ./backend/internal/config/... ./backend/internal/transport/http/...
go test ./backend/...   # 需要 axivow_test、axivow_test_app、axivow_test_http
make build-sandbox-manager build-sandbox-worker
```

Expected: 全部 PASS；如缺 DB，记录跳过项。

- [ ] **Step 2: 写状态文档**

记录：已实现任务、测试结果、构建结果、**未验证项**（Kata 启动、runc 容器启动、隔离、逃逸、并发、性能）、所需节点条件（Kata profile / runc profile）与验收命令。明确"代码完成 ≠ 已验收"。

- [ ] **Step 3: 提交**

```bash
git add docs/architecture/sandbox-runtime-phase-1-status.md
git commit -m "docs(sandbox): record phase 1 verification status"
```

---

## Phase 1 完成定义

满足以下全部条件才算完成：

1. 旧 `axivow-sandbox-runner` 进程、HTTP Server、Client、gVisor 队列执行路径、`configs/sandbox-runner.yaml` 与 `deployments/sandbox-runner/` 已删除；仓库中不存在 `sandbox.executor` 或 `legacy_runner`。
2. Backend 只经 Manager 调度 Worker 执行评估；证据仍写 `sandbox_runs`。
3. Worker 启动强制按配置 `runtimes` 逐项校验，至少一项可用；`kata` 缺 Kata/KVM 时该项失败，`runc` 只要求 Docker 注册；Task 创建只允许 `kata`。
4. Task Sandbox 创建、执行、销毁的单元与假 Docker 集成测试通过；`runtime` 选择、能力过滤与 runtime mismatch 断言通过。
5. 控制台只读 Sandbox API、执行记录/生命周期/日志接口与权限测试通过。
6. 前端 Sandbox 列表与详情页可用：状态、进度步骤、执行记录、日志、生命周期均来自真实 API；空态不伪造数据。
7. 新二进制可构建，YAML 严格校验，样例与文档齐全；节点部署文档包含 Kata profile 与 runc profile 的预装、preflight 与横向扩容步骤。
8. 未在真实节点执行的项目（Kata 需 KVM 节点，runc 需普通 Linux 节点）在状态文档中逐项标记，未声称通过。

## Phase 2/3 入口条件

- Phase 1 的 `protocol` 类型与 `sandbox` schema 冻结。
- Manager/Worker 协议有一次真实节点联调记录。
- 后续计划已拆分：
  - [Phase 2：Session / Persistent / Egress](2026-12-05-sandbox-runtime-phase-2-session-egress.md)
  - [Phase 3：控制台扩展与全面验收](2026-12-05-sandbox-runtime-phase-3-console-acceptance.md)
- 执行顺序固定为 Phase 1 → Phase 2 → Phase 3；不得跳过 Phase 1/2 的实机联调直接做 Phase 3 报告。
