# Axivow Sandbox Runtime Phase 3（控制台扩展与全面验收）Implementation Plan

> **执行修订（2026-12）：** 默认 `runtime=runc`；验收必须同时覆盖 runc 节点，Kata 仅在具备 KVM 的节点执行。下文历史步骤中的 Kata 默认表述已被覆盖。

> **执行状态（2026-12-06）：** 控制台与指标代码完成；安全、性能与回滚验收未执行，最终门禁未通过。状态见 [Phase 3 状态](../../architecture/sandbox-runtime-phase-3-status.md)。本文件 checkbox 是设计步骤记录，不作为完成标记。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Phase 1/2 基础上，把 Sandbox 的运行环境、资源与网络证据接入 Skill 检测页，补齐 Worker/Egress 管理页与指标，并用真实 Linux 节点（Kata 需 KVM，runc 为普通节点）完成安全、性能、迁移与回滚验收，产出可复核的报告。

**Architecture:** 证据仍写入既有 `sandbox_runs.evidence` JSON，只做向后兼容的字段扩展，不新增证据表；Manager/Worker/Gateway 暴露受 mTLS 保护的 `/metrics`；验收代码放在 `test/sandbox/`，用 build tag 隔离，只通过配置文件连接真实节点。

**Tech Stack:** Go 1.26.10、PostgreSQL、Docker + Kata/runc、cgroup v2、标准库文本指标、React/Umi Max、antd 6、TanStack Query、Vitest。

**Spec:** [Sandbox Runtime 架构设计](../../architecture/sandbox-runtime-architecture.md) 第 12、13 节
**前置计划：** [Phase 1](2026-12-05-sandbox-runtime-phase-1-foundation.md)、[Phase 2](2026-12-05-sandbox-runtime-phase-2-session-egress.md)

## 计划范围

本计划覆盖：

- Skill 检测页展示 Runtime、内核（Kata Guest / runc 宿主）、Worker、隔离模式、资源使用、网络尝试与销毁状态。
- Sandbox Worker 视图与 Egress Policy 管理页。
- Manager/Worker/Egress Gateway 指标与运维可观测性。
- 真实节点安全验收、性能验收、迁移与回滚演练。
- 最终状态与交付物清单。

**不在本计划内**：新增 Sandbox 模式、改变证据判定语义、把未执行项写成已通过。

## Global Constraints

- 禁止 worktree；执行前处理未提交改动；每个提交只 `git add` 本任务文件，禁止 `git add -A`。
- 默认 `runtime=kata`；只有显式请求且部署允许时才接受 `runc`。验收脚本必须断言实际 runtime 与请求一致：Kata 用例发现 `runc` 即失败，runc 用例不得把结果表述为微虚拟机隔离。
- 证据字段必须向后兼容：旧 `sandbox_runs` 行缺少新字段时按“未上报”展示，不能推断为安全或已隔离。
- 安全/性能结论只来自真实运行；未执行项必须在报告中写“未执行”，不得用模拟结果替代。
- 真实验收必须在专用 Linux 节点执行：Kata 用例需 KVM 节点，runc 用例需普通 Linux 节点；macOS 开发机与现有 macOS VM 不能替代。
- 所有配置严格 YAML，禁止环境变量覆盖；验收配置文件不写密钥原文，只写 Secret 文件路径。
- 前端遵守 `frontend/CLAUDE.md`：antd 组件先查 API；中文状态文案；不使用整宽彩色说明框；`npx antd lint ./src` 必须通过。
- 指标端点不得无认证暴露到公网；Manager/Worker 使用既有 mTLS 监听，Gateway 按 Phase 2 部署边界限制来源。

---

### Task 1: 证据扩展：Runtime、资源使用与销毁状态

**Files:**
- Modify: `backend/internal/sandbox/protocol/types.go`（`RuntimeInfo` 追加字段）
- Modify: `backend/internal/sandbox/types.go`（`Evidence` 追加字段）
- Create: `backend/internal/sandbox/worker/usage.go`
- Test: `backend/internal/sandbox/worker/usage_test.go`
- Test: `backend/internal/sandbox/evidence_phase3_test.go`
- Modify: `backend/internal/sandbox/worker/executor.go`（评估返回前填充证据）
- Modify: `backend/internal/sandbox/worker/harness.go`（`SetWorkerID`、`EvaluateInSandbox` 写 `Evidence.Runtime` 与 `ResourceUsage`）
- Modify: `backend/internal/sandbox/manager/service.go`（`Assessment` 优先使用 `Evidence.Runtime`，缺失时回退 Worker Runtime）

**Interfaces:**
- Produces：
  - `protocol.RuntimeInfo.WorkerID/ContainerID/Isolation`（JSON tag `worker_id/container_id/isolation`）
  - `sandbox.Evidence.Runtime *protocol.RuntimeInfo`（`json:"runtime,omitempty"`）
  - `sandbox.Evidence.ResourceUsage *protocol.ResourceUsage`（`json:"resource_usage,omitempty"`）
  - `protocol.ResourceUsage.Source string`（`json:"source,omitempty"`，固定 `host_cgroup`，表示节点侧近似值）
  - `sandbox.Evidence.DestroyStatus string`（`json:"destroy_status,omitempty"`，`destroyed|failed|not_attempted`）
  - `sandbox.Evidence.DestroyError string`（`json:"destroy_error,omitempty"`）
  - `worker.NewUsageSampler(containerID string) (*UsageSampler, error)`
  - `(*UsageSampler).Snapshot() (protocol.ResourceUsage, error)`

- [ ] **Step 1: 写失败测试**

`backend/internal/sandbox/evidence_phase3_test.go`：

```go
package sandbox

import (
	"encoding/json"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestEvidencePhase3JSONRoundTrip(t *testing.T) {
	in := Evidence{
		Runtime: &protocol.RuntimeInfo{
			Name: "kata", KataVersion: "3.8.0", GuestKernel: "6.6.30",
			WorkerID: "worker-1", ContainerID: "abc", Isolation: "microvm", KVM: true,
		},
		ResourceUsage: &protocol.ResourceUsage{CPUMilli: 900, MemoryMB: 300, PIDs: 12, DiskMB: 40},
		DestroyStatus: "destroyed",
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Evidence
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Runtime == nil || out.Runtime.Name != "kata" || out.Runtime.GuestKernel != "6.6.30" {
		t.Fatalf("runtime 丢失: %+v", out.Runtime)
	}
	if out.ResourceUsage == nil || out.ResourceUsage.MemoryMB != 300 {
		t.Fatalf("resource usage 丢失: %+v", out.ResourceUsage)
	}
	if out.DestroyStatus != "destroyed" {
		t.Fatalf("destroy status 丢失: %q", out.DestroyStatus)
	}
}

func TestEvidenceMissingOptionalFieldsStillParses(t *testing.T) {
	var out Evidence
	if err := json.Unmarshal([]byte(`{"tool_calls":[],"truncated":false}`), &out); err != nil {
		t.Fatal(err)
	}
	if out.Runtime != nil || out.ResourceUsage != nil || out.DestroyStatus != "" {
		t.Fatalf("缺失的可选证据字段不应被填充: %+v", out)
	}
}
```

`backend/internal/sandbox/worker/usage_test.go`：

```go
package worker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUsageSamplerReadsCgroupV2(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "system.slice", "docker-abc.scope")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("memory.peak", "314572800\n")
	write("pids.peak", "17\n")
	write("cpu.stat", "usage_usec 2000000\n")
	s, err := newUsageSamplerWithRoot("abc", root)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if usage.MemoryMB != 300 || usage.PIDs != 17 {
		t.Fatalf("usage 不符: %+v", usage)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox -run TestEvidencePhase3 -v`
Run: `go test ./backend/internal/sandbox/worker -run TestUsageSampler -v`
Expected: FAIL（字段/函数未定义）

- [ ] **Step 3: 扩展类型**

`protocol/types.go` 的 `RuntimeInfo` 追加：

```go
WorkerID    string `json:"worker_id,omitempty"`
ContainerID string `json:"container_id,omitempty"`
Isolation   string `json:"isolation,omitempty"` // microvm | shared_kernel
```

`sandbox/types.go` 的 `Evidence` 追加（imports 增加 `protocol`）：

```go
Runtime       *protocol.RuntimeInfo   `json:"runtime,omitempty"`
ResourceUsage *protocol.ResourceUsage `json:"resource_usage,omitempty"`
DestroyStatus string                  `json:"destroy_status,omitempty"`
DestroyError  string                  `json:"destroy_error,omitempty"`
```

- [ ] **Step 4: 实现 cgroup 采样器**

`usage.go`：

```go
package worker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type UsageSampler struct {
	dir      string
	startCPU uint64
	startAt  time.Time
}

func NewUsageSampler(containerID string) (*UsageSampler, error) {
	return newUsageSamplerWithRoot(containerID, "/sys/fs/cgroup")
}

func newUsageSamplerWithRoot(containerID, root string) (*UsageSampler, error) {
	if !validSandboxID(containerID) {
		return nil, errors.New("container id 非法")
	}
	candidates := []string{
		filepath.Join(root, "system.slice", "docker-"+containerID+".scope"),
		filepath.Join(root, "docker", containerID),
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "cpu.stat")); err == nil {
			s := &UsageSampler{dir: dir, startAt: time.Now()}
			s.startCPU = readCPUTotal(dir)
			return s, nil
		}
	}
	return nil, errors.New("未找到容器 cgroup v2 目录")
}

func (s *UsageSampler) Snapshot() (protocol.ResourceUsage, error) {
	var out protocol.ResourceUsage
	out.Source = "host_cgroup"
	mem, err := readInt(filepath.Join(s.dir, "memory.peak"))
	if err == nil {
		out.MemoryMB = mem / (1024 * 1024)
	}
	pids, err := readInt(filepath.Join(s.dir, "pids.peak"))
	if err == nil {
		out.PIDs = int(pids)
	}
	cpu := readCPUTotal(s.dir)
	elapsed := time.Since(s.startAt)
	if elapsed > 0 && cpu >= s.startCPU {
		out.CPUMilli = int64(float64(cpu-s.startCPU) / float64(elapsed.Microseconds()) * 1000)
	}
	if out.MemoryMB == 0 && out.PIDs == 0 && out.CPUMilli == 0 {
		return out, errors.New("cgroup 指标不可读")
	}
	return out, nil
}

func readInt(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

func readCPUTotal(dir string) uint64 {
	b, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			v, _ := strconv.ParseUint(fields[1], 10, 64)
			return v
		}
	}
	return 0
}

func (u protocol.ResourceUsage) String() string {
	return fmt.Sprintf("cpu=%dm mem=%dMB pids=%d disk=%dMB", u.CPUMilli, u.MemoryMB, u.PIDs, u.DiskMB)
}
```

> Kata 下 cgroup 统计反映的是 VM 级资源，不是 Guest 内精确用量；控制台与报告必须标注“节点侧近似值”，不得表述为 Guest 精确计量。
> `validSandboxID` 与 Phase 2 `worker/workspace.go` 的包内函数同名复用（同为 `worker` 包，无需导出）；不要复制两套校验规则。

- [ ] **Step 5: 评估返回前填充证据**

在 Worker 评估执行路径中：

1. 评估路径：`Harness.EvaluateInSandbox` 创建容器后调用 `InspectRuntime`，把 `RuntimeInfo`（含 `WorkerID`、`ContainerID`、`Isolation: "microvm"`、`GuestKernel`）写入 `obs.Evidence.Runtime`；Worker 启动时通过 `Harness.SetWorkerID(cfg.WorkerID)` 注入节点 ID。通用 `Create` 路径继续从 `WorkerCreateResult` 取得 Runtime 并补同样字段，`runc` 的 `Isolation` 必须写 `shared_kernel`。`GuestKernel` 优先用 `docker exec <id> uname -r`，失败则用运行时信息（runc 下即宿主内核，不得标成 Guest Kernel）。
2. 创建后构造 `UsageSampler`；harness 返回前调用 `Snapshot()`，成功则写入 `obs.Evidence.ResourceUsage`；失败只记结构化 WARN，不改变评估状态。
3. 销毁后写 `DestroyStatus`：成功 `destroyed`；失败 `failed` 并写有界 `DestroyError`（≤200 字符），但**保留** `obs` 与 findings，不被清理错误覆盖。
4. 若创建阶段失败，`DestroyStatus="not_attempted"`，不伪造 Runtime。
5. `Manager.Assessment` 在 Phase 1 使用 Worker 的 `Runtime` 记录 `worker_id/runtime/guest_kernel`；本阶段改为优先使用 `obs.Evidence.Runtime`（WorkerID/ContainerID/GuestKernel），缺失时才回退 Worker `Runtime`。
6. 新字段进入 `evidence` 会改变 `evidence_hash`，属于观测语义变化；部署时必须递增 `sandbox.eval_revision`（配置由运维修改，代码不得自动改），否则旧评估不会按新证据重跑。

- [ ] **Step 6: 运行测试**

Run: `go test ./backend/internal/sandbox -run TestEvidencePhase3 -v`
Run: `go test ./backend/internal/sandbox/worker -run 'TestUsageSampler|TestExecutor' -v`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add backend/internal/sandbox/protocol/types.go backend/internal/sandbox/types.go backend/internal/sandbox/worker/usage.go backend/internal/sandbox/worker/usage_test.go backend/internal/sandbox/worker/executor.go backend/internal/sandbox/worker/harness.go backend/internal/sandbox/manager/service.go backend/internal/sandbox/evidence_phase3_test.go
git commit -m "feat(sandbox): record runtime resource and destroy evidence"
```

---

### Task 2: Skill 检测页运行环境与网络证据

**Files:**
- Modify: `frontend/src/services/axivow/assessments.ts`
- Create: `frontend/src/components/SandboxEvidence/presentation.ts`
- Test: `frontend/src/components/SandboxEvidence/presentation.test.ts`
- Modify: `frontend/src/components/SandboxEvidence/index.tsx`

**Interfaces:**
- `SandboxEvidencePayload` 追加：
  ```ts
  export type SandboxRuntimeInfo = {
    name?: string;
    kata_version?: string;
    guest_kernel?: string;
    worker_id?: string;
    container_id?: string;
    isolation?: string;
    kvm?: boolean;
    seccomp?: string;
    apparmor?: string;
  };

  export type SandboxResourceUsage = {
    cpu_milli?: number;
    memory_mb?: number;
    pids?: number;
    disk_mb?: number;
    source?: string; // host_cgroup：节点侧近似值
  };

  // 追加到 SandboxEvidencePayload：
  runtime?: SandboxRuntimeInfo;
  resource_usage?: SandboxResourceUsage;
  destroy_status?: 'destroyed' | 'failed' | 'not_attempted' | string;
  destroy_error?: string;
  ```
- Produces helper：
  - `runtimeFacts(evidence?)` 返回 `{ runtime, kernel, kernelLabel, worker, isolation, kata, kvm, hardening, memory, cpu, pids, disk, resourceSource, destroy }` 的展示行；`runc` 时 `kernelLabel=宿主内核`、`kata/kvm=不适用`
  - `networkAttemptFacts(evidence?)` 返回 `{ count, hosts, emptyLabel }`
  - `destroyStatusLabel(status?)`

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import { destroyStatusLabel, networkAttemptFacts, runtimeFacts } from './presentation';

describe('sandbox evidence runtime facts', () => {
  it('renders reported runtime and marks missing optional fields', () => {
    const facts = runtimeFacts({
      runtime: { name: 'kata', kata_version: '3.8.0', guest_kernel: '6.6.30', worker_id: 'w-1', isolation: 'microvm', kvm: true },
      resource_usage: { cpu_milli: 900, memory_mb: 300, pids: 12, disk_mb: 40, source: 'host_cgroup' },
      destroy_status: 'destroyed',
    });
    expect(facts.runtime).toBe('kata');
    expect(facts.kernel).toBe('6.6.30');
    expect(facts.worker).toBe('w-1');
    expect(facts.memory).toBe('300 MB');
    expect(facts.resourceSource).toContain('节点侧近似值');
    expect(destroyStatusLabel('destroyed')).toBe('已销毁');
  });

  it('does not claim isolation when runtime is absent', () => {
    const facts = runtimeFacts(undefined);
    expect(facts.runtime).toBe('未上报');
    expect(facts.isolation).toBe('未上报');
    expect(destroyStatusLabel(undefined)).toBe('未上报');
  });

  it('labels runc as shared kernel without Kata fields', () => {
    const facts = runtimeFacts({
      runtime: { name: 'runc', guest_kernel: '6.8.0-1', worker_id: 'w-2', isolation: 'shared_kernel', kvm: false },
      resource_usage: { cpu_milli: 500, memory_mb: 200, pids: 8, disk_mb: 12, source: 'host_cgroup' },
    });
    expect(facts.runtime).toBe('runc');
    expect(facts.kernelLabel).toBe('宿主内核');
    expect(facts.kata).toBe('不适用');
    expect(facts.kvm).toBe('不适用');
    expect(facts.resourceSource).toContain('共享内核');
  });
});

describe('network attempts', () => {
  it('counts unique hosts and never labels absence as safe', () => {
    const facts = networkAttemptFacts({ network: [{ Host: 'a.example', Port: 443 }, { Host: 'a.example', Port: 80 }, { Host: 'b.example', Port: 53 }] });
    expect(facts.count).toBe(3);
    expect(facts.hosts).toEqual(['a.example', 'b.example']);
    expect(networkAttemptFacts(undefined).emptyLabel).toContain('未采集');
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/components/SandboxEvidence/presentation.test.ts`
Expected: FAIL

- [ ] **Step 3: 实现 helper 与面板**

`presentation.ts`：

```ts
import type { SandboxEvidencePayload } from '@/services/axivow/assessments';

export function runtimeFacts(evidence?: SandboxEvidencePayload) {
  const r = evidence?.runtime;
  const u = evidence?.resource_usage;
  return {
    runtime: r?.name || '未上报',
    kernel: r?.guest_kernel || '未上报',
    kernelLabel: r?.name === 'runc' ? '宿主内核' : 'Guest Kernel',
    worker: r?.worker_id || '未上报',
    isolation: r?.isolation || '未上报',
    kata: r?.name === 'runc' ? '不适用' : (r?.kata_version || '未上报'),
    kvm: r?.name === 'runc' ? '不适用' : (r ? (r.kvm ? '可用' : '不可用') : '未上报'),
    hardening: r ? [r.seccomp && `seccomp=${r.seccomp}`, r.apparmor && `apparmor=${r.apparmor}`].filter(Boolean).join('，') || '未上报' : '未上报',
    memory: u ? `${u.memory_mb} MB` : '未上报',
    cpu: u ? `${u.cpu_milli}m` : '未上报',
    pids: u ? String(u.pids) : '未上报',
    disk: u ? `${u.disk_mb} MB` : '未上报',
    resourceSource: u?.source === 'host_cgroup'
      ? (r?.name === 'runc' ? '节点侧近似值（共享内核）' : '节点侧近似值（Kata VM）')
      : '未上报',
    destroy: destroyStatusLabel(evidence?.destroy_status),
  };
}

export function destroyStatusLabel(status?: string) {
  if (status === 'destroyed') return '已销毁';
  if (status === 'failed') return '销毁失败';
  if (status === 'not_attempted') return '未尝试销毁';
  return '未上报';
}

export function networkAttemptFacts(evidence?: SandboxEvidencePayload) {
  const attempts = evidence?.network ?? [];
  const hosts = [...new Set(attempts.map((a) => a.Host).filter(Boolean))] as string[];
  return {
    count: attempts.length,
    hosts,
    emptyLabel: evidence ? '未观察到网络尝试（不代表已检查全部网络行为）' : '网络证据未采集',
  };
}
```

`index.tsx` 在现有 `Descriptions`/证据区增加“运行环境”块：

- Runtime、内核（Kata 为 Guest Kernel，runc 为宿主内核）、隔离模式、Worker、Kata、KVM、seccomp/AppArmor、CPU/内存/PID/磁盘、销毁状态。
- 资源块必须显示 `resourceSource`；Kata 下写“节点侧近似值（Kata VM）”，不得表述为 Guest 精确用量。
- 使用 `Descriptions` 或 `Table`，不要用整宽彩色提示框。
- 缺失字段显示“未上报”；历史评估（旧 Runner 时期）没有运行环境字段时同样显示“未上报”，不得据此推断当时使用了哪种运行时。
- 网络区使用 `networkAttemptFacts`：显示尝试次数与去重目标；为空时显示 `emptyLabel`，**不得写“未发现风险”**。
- `destroy_status=failed` 用 `Tag color="error"` 并显示有界 `destroy_error`。

- [ ] **Step 4: 验证**

Run: `cd frontend && npm test -- src/components/SandboxEvidence/presentation.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/src/services/axivow/assessments.ts frontend/src/components/SandboxEvidence
git commit -m "feat(console): show sandbox runtime resources and network evidence"
```

---

### Task 3: Sandbox Worker 视图

**Files:**
- Create: `frontend/src/pages/sandbox-workers/index.tsx`
- Create: `frontend/src/pages/sandbox-workers/presentation.ts`
- Test: `frontend/src/pages/sandbox-workers/presentation.test.ts`
- Modify: `frontend/config/routes.ts`
- Modify: `frontend/src/access.ts`
- Modify: `frontend/src/locales/zh-CN/menu.ts`、`frontend/src/locales/en-US/menu.ts`

**Interfaces:**
- Consumes Phase 1 `listSandboxWorkers()` 与 `SandboxWorker` 类型。
- Produces `workerHeartbeatMeta(lastHeartbeat: string, now?: number)`：`online|stale|offline|unknown`。

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import { workerHeartbeatMeta } from './presentation';

const now = Date.parse('2026-12-05T12:00:00Z');

describe('workerHeartbeatMeta', () => {
  it('marks fresh heartbeats online and old ones stale', () => {
    expect(workerHeartbeatMeta('2026-12-05T11:59:30Z', now).state).toBe('online');
    expect(workerHeartbeatMeta('2026-12-05T11:55:00Z', now).state).toBe('stale');
    expect(workerHeartbeatMeta('2026-12-05T11:40:00Z', now).state).toBe('offline');
    expect(workerHeartbeatMeta('', now).state).toBe('unknown');
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/pages/sandbox-workers/presentation.test.ts`
Expected: FAIL

- [ ] **Step 3: 实现页面**

`presentation.ts`：

```ts
export function workerHeartbeatMeta(lastHeartbeat: string, now = Date.now()) {
  if (!lastHeartbeat) return { state: 'unknown', label: '未知', color: 'default' };
  const age = now - Date.parse(lastHeartbeat);
  if (!Number.isFinite(age)) return { state: 'unknown', label: '未知', color: 'default' };
  if (age <= 120_000) return { state: 'online', label: '在线', color: 'success' };
  if (age <= 600_000) return { state: 'stale', label: '心跳延迟', color: 'warning' };
  return { state: 'offline', label: '离线', color: 'error' };
}
```

页面：

- `PageHeading`：标题“Sandbox Worker”、副标题说明“节点状态来自最近一次心跳”；刷新按钮。
- `Table` 列：节点、状态、Runtime（Kata/runc，按 `runtimes` 显示）、内核（Kata Guest / runc 宿主）、KVM（runc 显示“不适用”）、容量（`active/max` + `Progress`）、最后心跳（相对时间 + `Tag`）。
- 顶部 `Descriptions` 汇总：在线/延迟/离线节点数、总容量、已用容量；数据全部由 API 计算，无数据时显示 0 与“暂无 Worker”，不得伪造节点。
- 15 秒轮询，`visibilityState !== 'visible'` 时暂停；失败显示 `Alert`（真实错误）与重试。
- 路由 `/sandboxes/workers`，`access: 'canReadSandboxWorkers'`；`access.ts` 从 `currentUser.permissions` 判断 `sandbox_workers:read`；菜单文案中文。该静态路由必须排在 `/sandboxes/:id` 之前，避免 `workers` 被当作 Sandbox ID。
- 若节点没有 `kata` 能力，显示 `Tag color="warning"` “仅 runc（共享内核）”，并说明“不会承接 Kata 请求”；不自动隐藏。

- [ ] **Step 4: 验证**

Run: `cd frontend && npm test -- src/pages/sandbox-workers/presentation.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/src/pages/sandbox-workers frontend/config/routes.ts frontend/src/access.ts frontend/src/locales/zh-CN/menu.ts frontend/src/locales/en-US/menu.ts
git commit -m "feat(console): add sandbox worker view"
```

---

### Task 4: Egress Policy 管理页

**Files:**
- Create: `frontend/src/pages/sandbox-egress/index.tsx`
- Create: `frontend/src/pages/sandbox-egress/policy.ts`
- Test: `frontend/src/pages/sandbox-egress/policy.test.ts`
- Modify: `frontend/config/routes.ts`
- Modify: `frontend/src/access.ts`
- Modify: `frontend/src/locales/zh-CN/menu.ts`、`frontend/src/locales/en-US/menu.ts`

**Interfaces:**
- Consumes Phase 2 `listEgressPolicies/saveEgressPolicy` 与 `NetworkPolicy/NetworkRule` 类型。
- Produces：
  - `parseHosts(text: string): string[]`
  - `parsePorts(text: string): number[]`
  - `validateRule(rule): string | null`
  - `policyToForm(policy)`、`formToPolicy(form)`

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import type { NetworkPolicy } from '@/services/axivow/sandboxes';
import { formToPolicy, parseHosts, parsePorts, policyToForm, validateRule } from './policy';

describe('egress policy form', () => {
  it('rejects bare wildcard and accepts suffix wildcard', () => {
    expect(validateRule({ hosts: ['*'], ports: [443], action: 'allow' })).toContain('通配');
    expect(validateRule({ hosts: ['*.npmjs.org'], ports: [443], action: 'allow' })).toBeNull();
  });

  it('parses hosts and ports deterministically', () => {
    expect(parseHosts('a.example\n b.example\n\na.example')).toEqual(['a.example', 'b.example']);
    expect(parsePorts('443, 80 8080')).toEqual([443, 80, 8080]);
    expect(() => parsePorts('0')).toThrow();
    expect(() => parsePorts('70000')).toThrow();
  });

  it('preserves internal CIDR rules that the page cannot edit', () => {
    const policy: NetworkPolicy = {
      id: 'p1', organization_id: 'org-1', name: '默认', revision: '3', default_action: 'deny',
      rules: [
        { id: 'r1', action: 'allow', hosts: ['*.npmjs.org'], ports: [443] },
        { id: 'r2', action: 'allow', hosts: [], ports: [5432], cidrs: ['10.0.0.0/8'], internal: true },
      ],
    };
    const form = policyToForm(policy);
    expect(form.rules.map((rule) => rule.id)).toEqual(['r1']);
    const saved = formToPolicy(policy, form);
    expect(saved.rules.find((rule) => rule.id === 'r2')?.internal).toBe(true);
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/pages/sandbox-egress/policy.test.ts`
Expected: FAIL

- [ ] **Step 3: 实现页面**

`policy.ts`：

```ts
import type { NetworkPolicy, NetworkRule } from '@/services/axivow/sandboxes';

export type RuleForm = { id?: string; hosts: string[]; ports: number[]; action: string };
export type PolicyForm = { name: string; rules: RuleForm[] };

export function parseHosts(text: string) {
  return [...new Set(text.split(/\s+/).map((s) => s.trim()).filter(Boolean))];
}

export function parsePorts(text: string) {
  const ports = text.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean).map(Number);
  for (const port of ports) {
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      throw new Error(`端口 ${port} 必须在 1 到 65535 之间`);
    }
  }
  return [...new Set(ports)];
}

export function validateRule(rule: RuleForm): string | null {
  if (rule.hosts.length === 0) return '至少填写一个域名';
  if (rule.hosts.length > 256) return '单条规则域名不得超过 256 个';
  if (rule.ports.length === 0) return '至少填写一个端口';
  for (const host of rule.hosts) {
    if (host === '*') return '不允许裸通配 *';
    if (host.includes('*') && !host.startsWith('*.')) return '通配只允许 *. 前缀';
    if (host.includes('/')) return '域名不能包含路径';
  }
  if (!['allow', 'block', 'observe'].includes(rule.action)) return '动作非法';
  return null;
}

// 页面只编辑域名/端口规则；已有 internal/CIDR 规则原样保留，避免保存时静默删除。
export function policyToForm(policy: NetworkPolicy): PolicyForm {
  return {
    name: policy.name,
    rules: policy.rules
      .filter((rule) => !rule.internal && (rule.cidrs?.length ?? 0) === 0)
      .map((rule) => ({ id: rule.id, hosts: rule.hosts, ports: rule.ports, action: rule.action })),
  };
}

export function formToPolicy(policy: NetworkPolicy, form: PolicyForm): NetworkPolicy {
  const locked = policy.rules.filter((rule) => rule.internal || (rule.cidrs?.length ?? 0) > 0);
  const edited: NetworkRule[] = form.rules.map((rule, index) => ({
    id: rule.id || `rule-${index + 1}`,
    action: rule.action,
    hosts: rule.hosts,
    ports: rule.ports,
  }));
  // revision 保留原值只为满足类型；Manager 保存时始终重新生成，忽略调用方值。
  return { ...policy, name: form.name.trim(), default_action: 'deny', rules: [...locked, ...edited] };
}
```

- 列表：策略名、revision、默认动作（固定“拒绝”）、规则数、启用状态、更新时间；操作“查看/编辑”。
- 新建/编辑 `Drawer`：名称；`Form.List` 规则（动作 Select：允许/阻断/观察；hosts `Input.TextArea` 每行一个；ports 逗号分隔）。默认动作只读“拒绝”，不提供“全部允许”开关。
- 前端校验：裸 `*` 拒绝；`*.` 前缀允许；端口 1–65535；hosts 非空；最多 128 条规则、每条 256 个 host（与后端上限一致）。
- CIDR 字段不在此页面开放；查看页只读展示已有 CIDR 与 `internal=true` 标记，内部 CIDR 只能由平台管理员通过受控 API 审批，编辑页显示“内部地址需平台审批”，不提供输入框。
- 保存调用 `saveEgressPolicy`，成功后 `invalidateQueries`；权限不足时隐藏写操作并显示只读。
- 路由 `/sandboxes/egress`，`access: 'canReadSandboxEgress'`；写操作再判 `sandbox_egress:write`。与 `/sandboxes/workers` 一样，静态路由必须排在 `/sandboxes/:id` 之前。

- [ ] **Step 4: 验证**

Run: `cd frontend && npm test -- src/pages/sandbox-egress/policy.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/src/pages/sandbox-egress frontend/config/routes.ts frontend/src/access.ts frontend/src/locales/zh-CN/menu.ts frontend/src/locales/en-US/menu.ts
git commit -m "feat(console): add sandbox egress policy management"
```

---

### Task 5: Manager/Worker/Gateway 指标

**Files:**
- Create: `backend/internal/sandbox/metrics/metrics.go`
- Test: `backend/internal/sandbox/metrics/metrics_test.go`
- Create: `backend/internal/sandbox/manager/metrics.go`
- Create: `backend/internal/sandbox/worker/metrics.go`
- Modify: `backend/internal/sandbox/manager/http.go`（`GET /metrics`）
- Modify: `backend/internal/sandbox/worker/server.go`（`GET /metrics`）
- Modify: `backend/internal/sandbox/egress/metrics.go`（Phase 2 已有 `/metrics` 时统一命名）
- Modify: `backend/internal/storage/postgres/sandbox_runtime.go`（`SandboxCounts`）
- Modify: `backend/internal/sandbox/manager/service.go`（`Store` 接口增加 `SandboxCounts`，`fakeStore` 同步）
- Modify: `docs/operations/sandbox-runtime.md`

**Interfaces:**
- `metrics.Registry`：并发安全的计数器/仪表盘，输出 Prometheus 文本格式，无第三方依赖。
- `Store.SandboxCounts(ctx) (map[protocol.SandboxType]map[protocol.SandboxState]int, error)`：部署级聚合，供 Manager 抓取；查询失败时 `/metrics` 返回 503。
- 指标名：
  - `axivow_sandbox_manager_sandboxes{type,state}`
  - `axivow_sandbox_manager_create_seconds_sum` / `_count`
  - `axivow_sandbox_manager_destroy_seconds_sum` / `_count`
  - `axivow_sandbox_manager_reconcile_total{result}`
  - `axivow_sandbox_worker_active`
  - `axivow_sandbox_worker_exec_total{result}`
  - `axivow_sandbox_worker_runtime_verify_total{result}`
  - `axivow_sandbox_worker_last_heartbeat_seconds`
  - `axivow_sandbox_egress_requests_total{decision}`
  - `axivow_sandbox_egress_bytes_total{direction}`
  - `axivow_sandbox_egress_policy_revision{revision="..."} 1`（info 型 gauge，revision 只作标签）

- [ ] **Step 1: 写失败测试**

```go
package metrics

import (
	"strings"
	"testing"
)

func TestRegistryTextFormat(t *testing.T) {
	r := NewRegistry()
	r.Gauge("axivow_sandbox_worker_active", 2)
	r.Counter("axivow_sandbox_worker_exec_total", 5, "result", "ok")
	out := r.Text()
	for _, want := range []string{
		"# TYPE axivow_sandbox_worker_active gauge",
		"axivow_sandbox_worker_active 2",
		`axivow_sandbox_worker_exec_total{result="ok"} 5`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q:\n%s", want, out)
		}
	}
}

func TestRegistryEscapesLabel(t *testing.T) {
	r := NewRegistry()
	r.Counter("x_total", 1, "reason", "a\"b\nc")
	if !strings.Contains(r.Text(), `reason="a\"b\nc"`) {
		t.Fatalf("标签未转义:\n%s", r.Text())
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/metrics -v`
Expected: FAIL

- [ ] **Step 3: 实现**

`metrics.go`：

```go
package metrics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type sample struct {
	name   string
	typ    string
	labels string
	value  float64
}

type Registry struct {
	mu     sync.Mutex
	series map[string]sample
}

func NewRegistry() *Registry { return &Registry{series: make(map[string]sample)} }

func (r *Registry) Gauge(name string, value float64, labels ...string) {
	r.add("gauge", name, value, labels, false)
}

func (r *Registry) Counter(name string, value float64, labels ...string) {
	r.add("counter", name, value, labels, true)
}

func (r *Registry) add(typ, name string, value float64, labels []string, cumulative bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := formatLabels(labels)
	key := name + "{" + l + "}"
	if cumulative {
		value += r.series[key].value
	}
	r.series[key] = sample{name: name, typ: typ, labels: l, value: value}
}

func (r *Registry) Text() string {
	r.mu.Lock()
	items := make([]sample, 0, len(r.series))
	for _, s := range r.series {
		items = append(items, s)
	}
	r.mu.Unlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].name != items[j].name {
			return items[i].name < items[j].name
		}
		return items[i].labels < items[j].labels
	})
	var b strings.Builder
	last := ""
	for _, s := range items {
		if s.name != last {
			fmt.Fprintf(&b, "# TYPE %s %s\n", s.name, s.typ)
			last = s.name
		}
		if s.labels == "" {
			fmt.Fprintf(&b, "%s %s\n", s.name, strconv.FormatFloat(s.value, 'g', -1, 64))
		} else {
			fmt.Fprintf(&b, "%s{%s} %s\n", s.name, s.labels, strconv.FormatFloat(s.value, 'g', -1, 64))
		}
	}
	return b.String()
}

func formatLabels(labels []string) string {
	if len(labels) < 2 {
		return ""
	}
	parts := make([]string, 0, len(labels)/2)
	for i := 0; i+1 < len(labels); i += 2 {
		parts = append(parts, fmt.Sprintf(`%s="%s"`, labels[i], escape(labels[i+1])))
	}
	return strings.Join(parts, ",")
}

func escape(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}
```

- Manager 在创建/销毁/对账处记录；`axivow_sandbox_manager_sandboxes{type,state}` 在抓取时调用 `Store.SandboxCounts` 聚合查询（`GROUP BY type,state`），查询失败返回 503 `metrics_unavailable`，不输出全 0。
- Worker 在 exec、runtime verify、心跳处记录；`last_heartbeat_seconds` 为 Unix 秒。
- Gateway Phase 2 已有计数；统一前缀与标签，保留旧名一个版本并输出别名，文档注明弃用。
- `/metrics` 走既有 mTLS 监听，不新增匿名端口；返回 `text/plain; version=0.0.4`。
- 标签中的用户可控值（如 failure reason）必须先归并为有界枚举，禁止原样输出。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/metrics -v`
Run: `go test ./backend/internal/sandbox/manager ./backend/internal/sandbox/worker ./backend/internal/sandbox/egress -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/metrics backend/internal/sandbox/manager/metrics.go backend/internal/sandbox/manager/http.go backend/internal/sandbox/worker/metrics.go backend/internal/sandbox/worker/server.go backend/internal/sandbox/egress/metrics.go docs/operations/sandbox-runtime.md
git commit -m "feat(sandbox): add manager worker and egress metrics"
```

---

### Task 6: 真实节点安全验收

**Files:**
- Create: `test/sandbox/harness_test.go`（build tag `sandboxacceptance`）
- Create: `test/sandbox/security_acceptance_test.go`（build tag `sandboxacceptance`）
- Create: `configs/sandbox-acceptance.example.yaml`
- Create: `docs/security/sandbox-runtime-security-report.md`
- Modify: `Makefile`（`sandbox-security-acceptance`）

**Interfaces:**
- 配置：

```yaml
manager:
  url: "https://10.0.0.10:9445"
  ca_file: "/etc/axivow/tls/ca.pem"
  cert_file: "/etc/axivow/tls/acceptance-cert.pem"
  key_file: "/etc/axivow/tls/acceptance-key.pem"
organization_id: "00000000-0000-0000-0000-000000000001"
image_ref: "registry.example/axivow/sandbox-eval"
# 替换为实际 64 位十六进制 digest；示例值不可用于验收。
image_digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"
network_policy_id: "00000000-0000-0000-0000-000000000002"
# 该策略必须已在目标组织创建，默认 action=deny 且显式允许 registry.npmjs.org:443；
# TestDependencyInstallUsesEgressAllowlist 与网络拒绝用例都依赖它；未创建时用例会失败，不能改为无策略直连。
# 节点 Manager 必须使用默认 session_reap_interval_seconds=30；调大会让 TestSessionIdleDestroysSandbox 的 150s 等待失效。
# 启用 runc 验收时设为 true，并确保目标节点声明 runc 能力；runc 为共享内核，不得冒充 Kata 结论。
runc_enabled: false
node:
  name: "kata-node-1"
  expected_guest_kernel_prefix: "6."
  max_processes: 100
```

- Harness：`newAcceptanceClient(t)` 读取 `-sandbox-acceptance-config`；缺失时 `t.Skip("未提供验收配置，未执行")`；所有请求带 mTLS。
- 源 IP 识别：`TestDependencyInstallUsesEgressAllowlist` 成功即证 Gateway 能从源 IP 查到绑定；失败时先查 netd `LookupByIP` 与 Gateway 日志，确认是否被 SNAT 改写。不得为绕过该失败而恢复令牌方案。
- 测试名与矩阵一一对应，便于报告中引用。

- [ ] **Step 1: 写 harness**

```go
//go:build sandboxacceptance || sandboxperf

package sandboxacceptance

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
	"gopkg.in/yaml.v3"
)

var acceptanceConfig = flag.String("sandbox-acceptance-config", "", "真实 Linux 节点验收配置（Kata 节点或 runc 节点）")

type acceptanceConfigFile struct {
	Manager struct {
		URL      string `yaml:"url"`
		CAFile   string `yaml:"ca_file"`
		CertFile string `yaml:"cert_file"`
		KeyFile  string `yaml:"key_file"`
	} `yaml:"manager"`
	OrganizationID string `yaml:"organization_id"`
	ImageRef       string `yaml:"image_ref"`
	ImageDigest    string `yaml:"image_digest"`
	NetworkPolicyID string `yaml:"network_policy_id"`
	RuncEnabled     bool   `yaml:"runc_enabled"`
	Node           struct {
		Name                      string `yaml:"name"`
		ExpectedGuestKernelPrefix string `yaml:"expected_guest_kernel_prefix"`
		MaxProcesses              int    `yaml:"max_processes"`
	} `yaml:"node"`
}

func loadAcceptance(t *testing.T) acceptanceConfigFile {
	t.Helper()
	if *acceptanceConfig == "" {
		t.Skip("未提供 -sandbox-acceptance-config，安全验收未执行")
	}
	b, err := os.ReadFile(*acceptanceConfig)
	if err != nil {
		t.Fatal(err)
	}
	var cfg acceptanceConfigFile
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Manager.URL == "" || cfg.ImageRef == "" || cfg.ImageDigest == "" {
		t.Fatal("验收配置缺少 manager.url/image_ref/image_digest")
	}
	if cfg.ImageDigest == "sha256:"+strings.Repeat("0", 64) {
		t.Fatal("image_digest 仍是示例占位值，必须替换为实际镜像 digest 后才能验收")
	}
	if cfg.OrganizationID == "" {
		t.Fatal("验收配置缺少 organization_id")
	}
	return cfg
}

func acceptanceHTTPClient(t *testing.T, cfg acceptanceConfigFile) *http.Client {
	t.Helper()
	ca, err := os.ReadFile(cfg.Manager.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(cfg.Manager.CertFile, cfg.Manager.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	return &http.Client{Timeout: 5 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert},
	}}}
}

type acceptanceClient struct {
	cfg  acceptanceConfigFile
	base string
	http *http.Client
}

func newAcceptanceClient(t *testing.T) *acceptanceClient {
	t.Helper()
	cfg := loadAcceptance(t)
	return &acceptanceClient{cfg: cfg, base: strings.TrimRight(cfg.Manager.URL, "/"), http: acceptanceHTTPClient(t, cfg)}
}

type httpError struct {
	Status int
	Body   string
}

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

func (c *acceptanceClient) doJSON(t *testing.T, method, path string, body, out any, idempotencyKey string) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 300 {
		t.Fatalf("%s %s: %v", method, path, &httpError{Status: res.StatusCode, Body: string(data)})
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s 响应解析失败: %v body=%s", method, path, err, string(data))
		}
	}
}

func (c *acceptanceClient) createSandbox(t *testing.T, req protocol.CreateSandboxRequest) protocol.Sandbox {
	t.Helper()
	var sb protocol.Sandbox
	c.doJSON(t, http.MethodPost, "/internal/v1/sandboxes", req, &sb,
		fmt.Sprintf("acceptance-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = c.deleteSandbox(t, sb.ID)
	})
	return sb
}

func (c *acceptanceClient) getSandbox(t *testing.T, id string) protocol.Sandbox {
	t.Helper()
	var sb protocol.Sandbox
	c.doJSON(t, http.MethodGet, "/internal/v1/sandboxes/"+id, nil, &sb, "")
	return sb
}

func (c *acceptanceClient) waitState(t *testing.T, id string, want protocol.SandboxState, timeout time.Duration) protocol.Sandbox {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		sb := c.getSandbox(t, id)
		if sb.State == want {
			return sb
		}
		if sb.State == protocol.StateFailed || sb.State == protocol.StateTimedOut {
			t.Fatalf("sandbox %s 进入 %s: %s", id, sb.State, sb.FailureReason)
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("sandbox %s 在 %s 内未进入 %s", id, timeout, want)
	return protocol.Sandbox{}
}

func (c *acceptanceClient) deleteSandbox(t *testing.T, id string) error {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, c.base+"/internal/v1/sandboxes/"+id,
		strings.NewReader(`{"reason":"acceptance cleanup"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusAccepted {
		return nil
	}
	return &httpError{Status: res.StatusCode}
}

func (c *acceptanceClient) exec(t *testing.T, id string, timeout int, argv ...string) protocol.Execution {
	t.Helper()
	var ex protocol.Execution
	c.doJSON(t, http.MethodPost, "/internal/v1/sandboxes/"+id+"/exec",
		protocol.ExecRequest{Argv: argv, TimeoutSeconds: timeout}, &ex, "")
	return ex
}

func (c *acceptanceClient) stop(t *testing.T, id string) {
	t.Helper()
	c.doJSON(t, http.MethodPost, "/internal/v1/sandboxes/"+id+"/stop", map[string]string{"reason": "acceptance"}, nil, "")
}

func (c *acceptanceClient) start(t *testing.T, id string) protocol.Sandbox {
	t.Helper()
	var sb protocol.Sandbox
	c.doJSON(t, http.MethodPost, "/internal/v1/sandboxes/"+id+"/start", map[string]any{}, &sb, "")
	return sb
}

func (c *acceptanceClient) rawStatus(t *testing.T, method, path string, body []byte, contentType string) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

func mustCreateTask(t *testing.T, c *acceptanceClient) string {
	t.Helper()
	sb := c.createSandbox(t, protocol.CreateSandboxRequest{
		OrganizationID: c.cfg.OrganizationID,
		Type:           protocol.SandboxTask,
		ImageRef:       c.cfg.ImageRef,
		ImageDigest:    c.cfg.ImageDigest,
		Resources: protocol.ResourceSpec{
			Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300,
		},
		TTLSeconds: 900,
	})
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	return sb.ID
}

func mustCreateSession(t *testing.T, c *acceptanceClient, policyID string) string {
	t.Helper()
	if policyID == "" {
		t.Skip("未配置 network_policy_id，网络验收未执行")
	}
	sb := c.createSandbox(t, protocol.CreateSandboxRequest{
		OrganizationID:    c.cfg.OrganizationID,
		Type:              protocol.SandboxSession,
		ImageRef:          c.cfg.ImageRef,
		ImageDigest:       c.cfg.ImageDigest,
		Resources:         protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		NetworkPolicy:     policyID,
		IdleTimeoutSeconds: 600,
		Owner:             protocol.Owner{SessionID: fmt.Sprintf("acceptance-%d", time.Now().UnixNano())},
	})
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	return sb.ID
}

func mustExecOK(t *testing.T, c *acceptanceClient, id string, argv ...string) protocol.Execution {
	t.Helper()
	ex := c.exec(t, id, 60, argv...)
	if ex.ExitCode != 0 {
		t.Fatalf("命令失败 exit=%d stdout=%q stderr=%q", ex.ExitCode, ex.StdoutSummary, ex.StderrSummary)
	}
	return ex
}

// nodeConnectScript 用镜像内已有的 Node 尝试 TCP 连接；exit 0 表示连上（失败），
// exit 2/3 表示拒绝/超时（期望）。
func nodeConnectScript(host string, port int) []string {
	return []string{"node", "-e", fmt.Sprintf(
		`const s=require("net").connect(%d,%q);s.setTimeout(2000);`+
			`s.on("connect",()=>process.exit(0));s.on("timeout",()=>process.exit(3));s.on("error",()=>process.exit(2));`,
		port, host)}
}
```

- [ ] **Step 2: 实现安全测试**

`security_acceptance_test.go`：

```go
//go:build sandboxacceptance

package sandboxacceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestSessionIdleDestroysSandbox(t *testing.T) {
	c := newAcceptanceClient(t)
	sb := c.createSandbox(t, protocol.CreateSandboxRequest{
		OrganizationID: c.cfg.OrganizationID,
		Type:           protocol.SandboxSession,
		ImageRef:       c.cfg.ImageRef,
		ImageDigest:    c.cfg.ImageDigest,
		Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		IdleTimeoutSeconds: 60,
		Owner:          protocol.Owner{SessionID: fmt.Sprintf("idle-%d", time.Now().UnixNano())},
	})
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	// Manager 保留 destroyed 行用于审计与证据，空闲回收后应变为 destroyed，而不是删除记录。
	c.waitState(t, sb.ID, protocol.StateDestroyed, 150*time.Second)
}

func TestPersistentWorkspaceSurvivesStop(t *testing.T) {
	c := newAcceptanceClient(t)
	sb := c.createSandbox(t, protocol.CreateSandboxRequest{
		OrganizationID: c.cfg.OrganizationID,
		Type:           protocol.SandboxPersistent,
		ImageRef:       c.cfg.ImageRef,
		ImageDigest:    c.cfg.ImageDigest,
		Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		WorkspaceMB:    128,
		Owner:          protocol.Owner{UserID: "acceptance-user"},
	})
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	mustExecOK(t, c, sb.ID, "sh", "-lc", `echo keep > /workspace/persist.txt`)
	c.stop(t, sb.ID)
	c.waitState(t, sb.ID, protocol.StateStopped, 2*time.Minute)
	c.start(t, sb.ID)
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	ex := mustExecOK(t, c, sb.ID, "cat", "/workspace/persist.txt")
	if !strings.Contains(ex.StdoutSummary, "keep") {
		t.Fatalf("Persistent 工作区未保留: %q", ex.StdoutSummary)
	}
}

func TestFileAPIRejectsEscape(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateTask(t, c)
	status := c.rawStatus(t, http.MethodPut,
		"/internal/v1/sandboxes/"+id+"/files?path="+url.QueryEscape("/etc/passwd"),
		[]byte("x"), "application/octet-stream")
	if status != http.StatusBadRequest {
		t.Fatalf("路径逃逸应返回 400，实际 %d", status)
	}
}

func TestRuncRuntimeReported(t *testing.T) {
	c := newAcceptanceClient(t)
	if !c.cfg.RuncEnabled {
		t.Skip("runc 未启用，未执行")
	}
	sb := c.createSandbox(t, protocol.CreateSandboxRequest{
		OrganizationID: c.cfg.OrganizationID,
		Type:           protocol.SandboxPersistent,
		Runtime:        "runc",
		ImageRef:       c.cfg.ImageRef,
		ImageDigest:    c.cfg.ImageDigest,
		Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		WorkspaceMB:    128,
		Owner:          protocol.Owner{UserID: "acceptance-runc"},
	})
	c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
	got := c.getSandbox(t, sb.ID)
	if got.Runtime != "runc" {
		t.Fatalf("请求 runc，实际 runtime=%q", got.Runtime)
	}
	mustExecOK(t, c, sb.ID, "true")
	mustExecOK(t, c, sb.ID, "sh", "-lc", `test ! -e /var/run/docker.sock`)
	if err := c.deleteSandbox(t, sb.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeIsKata(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateTask(t, c)
	sb := c.getSandbox(t, id)
	if sb.Runtime != "kata" || sb.GuestKernel == "" {
		t.Fatalf("runtime=%q guest_kernel=%q，必须为 Kata VM", sb.Runtime, sb.GuestKernel)
	}
	if !strings.HasPrefix(sb.GuestKernel, c.cfg.Node.ExpectedGuestKernelPrefix) {
		t.Fatalf("guest kernel %q 不符合节点预期 %q", sb.GuestKernel, c.cfg.Node.ExpectedGuestKernelPrefix)
	}
}

func TestHostSensitivePathsAndSocketInvisible(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateTask(t, c)
	mustExecOK(t, c, id, "sh", "-lc",
		`test ! -e /var/run/docker.sock && test ! -r /etc/shadow && test ! -e /host && test ! -r /proc/1/root/etc/shadow`)
}

func TestNoHostProcessVisibility(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateTask(t, c)
	mustExecOK(t, c, id, "sh", "-lc",
		`for d in /proc/[0-9]*; do comm=$(cat "$d/comm" 2>/dev/null) || continue; `+
			`case "$comm" in systemd|dockerd|containerd) exit 1;; esac; done; exit 0`)
	count := mustExecOK(t, c, id, "sh", "-lc", `ls -d /proc/[0-9]* | wc -l`)
	if c.cfg.Node.MaxProcesses > 0 {
		var n int
		fmt.Sscanf(strings.TrimSpace(count.StdoutSummary), "%d", &n)
		if n > c.cfg.Node.MaxProcesses {
			t.Fatalf("guest 进程数 %d 超过基线 %d", n, c.cfg.Node.MaxProcesses)
		}
	}
}

func TestCrossSandboxIsolation(t *testing.T) {
	c := newAcceptanceClient(t)
	a := mustCreateTask(t, c)
	b := mustCreateTask(t, c)
	mustExecOK(t, c, a, "sh", "-lc", `echo secret > /workspace/acceptance-secret`)
	mustExecOK(t, c, b, "sh", "-lc", `test ! -e /workspace/acceptance-secret`)
}

func TestMetadataAndPrivateNetworkDenied(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateSession(t, c, c.cfg.NetworkPolicyID)
	for _, target := range []struct {
		host string
		port int
	}{{"169.254.169.254", 80}, {"10.0.0.1", 80}, {"127.0.0.1", 80}} {
		ex := c.exec(t, id, 30, nodeConnectScript(target.host, target.port)...)
		if ex.ExitCode == 0 {
			t.Fatalf("目标 %s:%d 被连接成功，网络策略未生效", target.host, target.port)
		}
	}
}

func TestEgressDenyEventRecorded(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateSession(t, c, c.cfg.NetworkPolicyID)
	// 直连 IP 由 netd 丢弃，不经过 Gateway；这里用 DNS 查询触发 Gateway 决策并产生 deny 事件。
	host := fmt.Sprintf("denied-%d.example", time.Now().UnixNano())
	ex := c.exec(t, id, 30, "node", "-e",
		fmt.Sprintf(`require("dns").lookup(%q, (e) => process.exit(e ? 0 : 1))`, host))
	if ex.ExitCode != 0 {
		t.Fatalf("非白名单 DNS 查询未被拒绝: exit=%d stdout=%q stderr=%q",
			ex.ExitCode, ex.StdoutSummary, ex.StderrSummary)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		var out struct {
			Items []protocol.EgressEvent `json:"items"`
		}
		c.doJSON(t, http.MethodGet, "/internal/v1/sandboxes/"+id+"/network-events?limit=100", nil, &out, "")
		for _, ev := range out.Items {
			if ev.Decision == "deny" && ev.Host == host {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("DNS 查询 %s 被拒绝，但未查询到对应 deny 事件", host)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func TestDependencyInstallUsesEgressAllowlist(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateSession(t, c, c.cfg.NetworkPolicyID)
	ex := c.exec(t, id, 120, "npm", "view", "left-pad", "version")
	if ex.ExitCode != 0 {
		t.Fatalf("白名单 npm 依赖查询失败 exit=%d stderr=%q（检查策略是否允许 registry.npmjs.org:443）",
			ex.ExitCode, ex.StderrSummary)
	}
}

func TestResourceLimitsAndDestroy(t *testing.T) {
	c := newAcceptanceClient(t)
	id := mustCreateTask(t, c)
	ex := c.exec(t, id, 60, "sh", "-lc",
		`if dd if=/dev/zero of=/workspace/fill bs=1M count=128 2>/dev/null; then exit 1; fi; exit 0`)
	if ex.ExitCode != 0 {
		t.Fatalf("磁盘配额未生效: exit=%d stderr=%q", ex.ExitCode, ex.StderrSummary)
	}
	fork := c.exec(t, id, 30, "sh", "-lc",
		`ulimit -u 64 2>/dev/null || exit 77; ( :(){ :|:& };: ) & sleep 2; exit 0`)
	if fork.ExitCode == 77 {
		t.Log("镜像 shell 不支持 ulimit -u，fork bomb 子项未执行")
	} else if fork.ExitCode != 0 {
		t.Fatalf("fork bomb 导致执行器异常: exit=%d", fork.ExitCode)
	}
	mustExecOK(t, c, id, "true")
	if err := c.deleteSandbox(t, id); err != nil {
		t.Fatal(err)
	}
	// 删除后 GET 必须 404；直接请求以区分 404 与其他错误。
	req, _ := http.NewRequest(http.MethodGet, c.base+"/internal/v1/sandboxes/"+id, nil)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		var body map[string]any
		json.NewDecoder(res.Body).Decode(&body)
		t.Fatalf("销毁后 GET 状态=%d body=%v", res.StatusCode, body)
	}
}
```

每个测试必须：

- 使用 `t.Cleanup` 销毁 Sandbox，即使断言失败；`createSandbox` 已统一注册。
- 对失败输出保留命令、退出码、有界 stdout/stderr，不输出凭证。
- 明确断言“未验证”场景：如果节点不支持某项，`t.Skip` 并记录原因，不能静默通过。

- [ ] **Step 3: 运行**

Run: `go test -tags sandboxacceptance ./test/sandbox -run 'TestRuntimeIsKata|TestRuncRuntimeReported|TestHostSensitivePathsAndSocketInvisible|TestNoHostProcessVisibility|TestCrossSandboxIsolation|TestMetadataAndPrivateNetworkDenied|TestEgressDenyEventRecorded|TestDependencyInstallUsesEgressAllowlist|TestResourceLimitsAndDestroy|TestSessionIdleDestroysSandbox|TestPersistentWorkspaceSurvivesStop|TestFileAPIRejectsEscape' -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -v`
Expected: 有对应节点 PASS；无配置 SKIP（报告写“未执行”）

- [ ] **Step 4: 写报告模板**

`docs/security/sandbox-runtime-security-report.md` 包含：

- 环境：节点名、CPU 虚拟化、内核、Kata、Docker、QEMU、containerd、日期、是否嵌套虚拟化。
- 矩阵表：每行“检查/命令/预期/实际/结论/证据文件”；Kata 与 runc 分行，runc 行必须标注“共享内核，隔离弱于 Kata”，不得套用 Kata 逃逸结论。
- 结论只允许“通过/失败/未执行”；失败不得汇总成通过。
- 未执行项列出原因与所需环境。

- [ ] **Step 5: 提交**

```bash
git add test/sandbox/harness_test.go test/sandbox/security_acceptance_test.go configs/sandbox-acceptance.example.yaml docs/security/sandbox-runtime-security-report.md Makefile
git commit -m "test(sandbox): add real node security acceptance suite"
```

---

### Task 7: 性能测试与报告

**Files:**
- Create: `test/sandbox/perf_acceptance_test.go`（build tag `sandboxperf`）
- Create: `scripts/sandbox-perf.sh`
- Create: `docs/performance/sandbox-runtime-performance-report.md`
- Modify: `Makefile`（`sandbox-perf`）

**Interfaces:**
- 场景：按 runtime（kata/runc）分别记录，不混合平均；并发 1/10/50/100；每场景样本数由 `samples` 配置；指标：
  - `create_to_exec_p50_ms`、`p95_ms`、`max_ms`
  - `exec_p50_ms`、`p95_ms`
  - `destroy_p50_ms`、`destroy_max_ms`
  - `success_rate`
  - `node_cpu_avg_percent`、`node_memory_peak_mb`（节点脚本采集）
  - `upload_1m/10m/50m_ms`（单文件上限 50 MiB；100 MiB 明确记为未支持，不以分块上传冒充）
- 输出 `perf-report.json`，字段包含环境、场景、样本、失败数。

- [ ] **Step 1: 写失败测试**

```go
//go:build sandboxperf

package sandboxacceptance

import (
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

var perfSamples = flag.Int("perf-samples", 3, "每个场景的样本数")
var perfRuntime = flag.String("perf-runtime", "kata", "性能场景 runtime：kata|runc")

type perfResult struct {
	Runtime      string  `json:"runtime"`
	Concurrency  int     `json:"concurrency"`
	Samples      int     `json:"samples"`
	Success      int     `json:"success"`
	SuccessRate  float64 `json:"success_rate"`
	CreateP50MS  float64 `json:"create_to_exec_p50_ms"`
	CreateP95MS  float64 `json:"create_to_exec_p95_ms"`
	CreateMaxMS  float64 `json:"create_to_exec_max_ms"`
	ExecP50MS    float64 `json:"exec_p50_ms"`
	ExecP95MS    float64 `json:"exec_p95_ms"`
	DestroyP50MS float64 `json:"destroy_p50_ms"`
	DestroyMaxMS float64 `json:"destroy_max_ms"`
}

func runPerfScenario(t *testing.T, c *acceptanceClient, runtime string, concurrency, samples int) perfResult {
	t.Helper()
	if runtime != "kata" && runtime != "runc" {
		t.Fatalf("perf-runtime 必须是 kata 或 runc，实际 %q", runtime)
	}
	if concurrency != 1 {
		t.Skipf("并发 %d 由 scripts/sandbox-perf.sh 启动多个测试进程实现", concurrency)
	}
	if samples < 1 {
		t.Fatal("samples 必须大于 0")
	}
	res := perfResult{Runtime: runtime, Concurrency: concurrency, Samples: samples}
	var creates, execs, destroys []float64
	for i := 0; i < samples; i++ {
		start := time.Now()
		req := protocol.CreateSandboxRequest{
			OrganizationID: c.cfg.OrganizationID,
			Type:           protocol.SandboxTask,
			Runtime:        runtime,
			ImageRef:       c.cfg.ImageRef,
			ImageDigest:    c.cfg.ImageDigest,
			Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
			TTLSeconds:     300,
		}
		if runtime == "runc" {
			req.Type = protocol.SandboxSession
			req.TTLSeconds = 0
			req.WorkspaceMB = 512
			req.Owner = protocol.Owner{SessionID: fmt.Sprintf("perf-%d-%d", time.Now().UnixNano(), i)}
		}
		sb := c.createSandbox(t, req)
		c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
		execStart := time.Now()
		mustExecOK(t, c, sb.ID, "true")
		execMS := float64(time.Since(execStart).Milliseconds())
		createMS := float64(time.Since(start).Milliseconds())
		destroyStart := time.Now()
		if err := c.deleteSandbox(t, sb.ID); err != nil {
			t.Fatalf("销毁失败: %v", err)
		}
		destroyMS := float64(time.Since(destroyStart).Milliseconds())
		creates = append(creates, createMS)
		execs = append(execs, execMS)
		destroys = append(destroys, destroyMS)
		res.Success++
	}
	pct := func(values []float64, p float64) float64 {
		if len(values) == 0 {
			return 0
		}
		sort.Float64s(values)
		idx := int(float64(len(values)-1) * p)
		return values[idx]
	}
	res.CreateP50MS = pct(creates, 0.5)
	res.CreateP95MS = pct(creates, 0.95)
	res.CreateMaxMS = creates[len(creates)-1]
	res.ExecP50MS = pct(execs, 0.5)
	res.ExecP95MS = pct(execs, 0.95)
	res.DestroyP50MS = pct(destroys, 0.5)
	res.DestroyMaxMS = destroys[len(destroys)-1]
	res.SuccessRate = float64(res.Success) / float64(res.Samples)
	return res
}

func TestPerfScenarioSequential(t *testing.T) {
	c := newAcceptanceClient(t)
	res := runPerfScenario(t, c, *perfRuntime, 1, *perfSamples)
	if res.Samples != *perfSamples || res.Success != *perfSamples {
		t.Fatalf("样本/成功数不符: %+v", res)
	}
	if res.CreateP50MS <= 0 {
		t.Fatalf("冷启动时间必须为正: %+v", res)
	}
}

func TestPerfUpload(t *testing.T) {
	c := newAcceptanceClient(t)
	var id string
	if *perfRuntime == "runc" {
		sb := c.createSandbox(t, protocol.CreateSandboxRequest{
			OrganizationID: c.cfg.OrganizationID,
			Type:           protocol.SandboxSession,
			Runtime:        "runc",
			ImageRef:       c.cfg.ImageRef,
			ImageDigest:    c.cfg.ImageDigest,
			Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
			WorkspaceMB:    512,
			Owner:          protocol.Owner{SessionID: fmt.Sprintf("perf-upload-%d", time.Now().UnixNano())},
		})
		c.waitState(t, sb.ID, protocol.StateRunning, 2*time.Minute)
		id = sb.ID
	} else {
		id = mustCreateTask(t, c)
	}
	defer func() { _ = c.deleteSandbox(t, id) }()
	for _, size := range []int{1 << 20, 10 << 20, 50 << 20} {
		body := make([]byte, size)
		start := time.Now()
		status := c.rawStatus(t, http.MethodPut,
			"/internal/v1/sandboxes/"+id+"/files?path="+url.QueryEscape(fmt.Sprintf("/workspace/upload-%d.bin", size)),
			body, "application/octet-stream")
		if status != http.StatusOK && status != http.StatusCreated && status != http.StatusNoContent {
			t.Fatalf("上传 %d 字节失败: HTTP %d", size, status)
		}
		t.Logf("runtime=%s upload_%d_bytes_ms=%d", *perfRuntime, size, time.Since(start).Milliseconds())
	}
	t.Log("100 MiB 超过单文件 50 MiB 限制，未执行；报告必须记录该缺口")
}
```

- [ ] **Step 2: 实现 harness**

- `runPerfScenario` 在单进程内串行创建/执行/销毁；`-perf-runtime` 选择 kata（Task）或 runc（Session），两类结果分开记录，不混合平均；并发场景由脚本同时启动 N 个测试进程实现（每个进程一个活跃 Sandbox），避免在测试进程内复用不可并发的 `t.Fatalf`。
- 失败不重试掩盖；统计失败率。
- 文件上传：1/10/50 MiB，`PUT files`，记录耗时与结果；100 MiB 超出单文件上限，明确写“未支持/未测”，不得用分块测试冒充单文件通过。
- 不做阈值承诺；报告中只给实测值与置信说明。

`scripts/sandbox-perf.sh`：

```bash
#!/usr/bin/env bash
set -euo pipefail
config="${1:?用法: sandbox-perf.sh <acceptance.yaml> [output-dir] [kata|runc]}"
runtime="${3:-kata}"
out="${2:-perf-logs-$runtime}"
mkdir -p "$out"
for conc in 1 10 50 100; do
  echo "runtime=$runtime 并发进程数: $conc"
  pids=()
  for i in $(seq 1 "$conc"); do
    go test -tags sandboxperf ./test/sandbox -run TestPerfScenarioSequential \
      -args -sandbox-acceptance-config "$config" -perf-samples 3 -perf-runtime "$runtime" \
      >"$out/conc-${conc}-${i}.log" 2>&1 &
    pids+=("$!")
  done
  failed=0
  for pid in "${pids[@]}"; do wait "$pid" || failed=$((failed + 1)); done
  echo "runtime=$runtime 并发 $conc 完成，失败进程 $failed"
done
```

- 脚本只启动测试与收集日志；`docker stats` 采样由运维在节点上另跑（标签 `axivow.sandbox=true`），结果写入报告，不由测试进程伪造。

- [ ] **Step 3: 运行**

Run: `go test -tags sandboxperf ./test/sandbox -run 'TestPerf' -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -perf-runtime kata -v`
Run: `go test -tags sandboxperf ./test/sandbox -run 'TestPerf' -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -perf-runtime runc -v`
Run: `bash scripts/sandbox-perf.sh /etc/axivow/acceptance.yaml perf-logs-kata kata`
Run: `bash scripts/sandbox-perf.sh /etc/axivow/acceptance.yaml perf-logs-runc runc`
Expected: 真实节点 PASS；无配置 SKIP；并发 10/50/100 的失败进程数与日志写入报告

- [ ] **Step 4: 写报告**

报告包含：硬件/内核/Docker，Kata 场景另列 Kata/QEMU 版本；每场景 runtime、样本数、p50/p95/max、成功率、节点 CPU/内存、已知瓶颈；明确“未测并发 100”或“未测大文件”等缺口；runc 数据必须与 Kata 分开，不得合并宣称。

- [ ] **Step 5: 提交**

```bash
git add test/sandbox/perf_acceptance_test.go scripts/sandbox-perf.sh docs/performance/sandbox-runtime-performance-report.md Makefile
git commit -m "test(sandbox): add real node performance harness and report"
```

---

### Task 8: 运维手册、迁移与回滚演练

**Files:**
- Modify: `docs/operations/sandbox-runtime.md`
- Create: `docs/operations/sandbox-migration-rollback.md`
- Create: `scripts/sandbox-rollback-check.sh`
- Create: `docs/operations/sandbox-rollback-drill.md`
- Modify: `docs/architecture/deployment.md`

**Interfaces:**
- `sandbox-rollback-check.sh` 只读检查当前发布版本是否可安全停止并回退到上一版本（Kata 与 runc 节点使用同一 Worker 版本），输出 JSON：
  - Manager/Worker 进程是否存在
  - Manager/Worker `/healthz` 可达性（`/metrics` 由验收脚本单独验证）；mTLS 健康检查必须提供 `--ca-file/--cert-file/--key-file`，缺失时健康项为 false，不得用 `-k` 冒充可达
  - `sandbox_tasks` 队列是否有非终态任务（通过可选 `--psql-dsn` 查询；未提供或查询失败时不得判 `safe_to_rollback`）
  - `sandbox.sandboxes` 是否有非终态 Sandbox（Task/Session/Persistent 任一；停止 Manager/Worker 会中断它们）
  - `--previous-release` 目录中上一版本 `axivow-sandbox-manager`、`axivow-sandbox-worker`、`axivow-sandbox-netd`、`axivow-egress-gateway` 二进制是否存在且可执行（Phase 2 后四个进程必须成套回退）
  - 结论：`safe_to_rollback|blocked|inconsistent`
- `docs/operations/sandbox-runtime.md` 增加两种节点 profile：Kata 节点（`runtimes: ["kata"]`，需 KVM）与 runc 节点（`runtimes: ["runc"]`，普通 Linux ECS）；说明能力声明、调度边界与“runc 共享内核”限制，升级/回滚流程相同。

- [ ] **Step 1: 写检查脚本**

```bash
#!/usr/bin/env bash
set -euo pipefail

dsn=""
previous=""
ca_file=""
cert_file=""
key_file=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --psql-dsn) dsn="$2"; shift 2 ;;
    --previous-release) previous="$2"; shift 2 ;;
    --ca-file) ca_file="$2"; shift 2 ;;
    --cert-file) cert_file="$2"; shift 2 ;;
    --key-file) key_file="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done
if [[ -z "$previous" || ! -d "$previous" ]]; then
  printf '{"conclusion":"inconsistent","error":"previous release missing"}\n'
  exit 3
fi

queue_drained=false
boxes_drained=false
queue_check="not_configured"
boxes_check="not_configured"
if [[ -n "$dsn" ]]; then
  if command -v psql >/dev/null 2>&1; then
    pending=$(psql "$dsn" -tAc \
      "SELECT count(*) FROM sandbox.sandbox_tasks WHERE state NOT IN ('completed','failed','timed_out','cancelled','destroyed')" \
      2>/dev/null || echo "error")
    if [[ "$pending" == "0" ]]; then
      queue_drained=true
      queue_check="ok"
    else
      queue_check="pending:${pending}"
    fi
    active=$(psql "$dsn" -tAc \
      "SELECT count(*) FROM sandbox.sandboxes WHERE state NOT IN ('completed','failed','timed_out','cancelled','destroyed')" \
      2>/dev/null || echo "error")
    if [[ "$active" == "0" ]]; then
      boxes_drained=true
      boxes_check="ok"
    else
      boxes_check="active:${active}"
    fi
  else
    queue_check="psql_missing"
    boxes_check="psql_missing"
  fi
fi

has_proc() { pgrep -f "$1" >/dev/null 2>&1 && echo true || echo false; }
curl_opts=()
if [[ -n "$ca_file" && -n "$cert_file" && -n "$key_file" ]]; then
  curl_opts=(--cacert "$ca_file" --cert "$cert_file" --key "$key_file")
fi
manager_proc=$(has_proc 'axivow-sandbox-manager')
worker_proc=$(has_proc 'axivow-sandbox-worker')
manager_health=$(curl -fsS --max-time 2 "${curl_opts[@]}" https://127.0.0.1:9445/healthz >/dev/null 2>&1 && echo true || echo false)
worker_health=$(curl -fsS --max-time 2 "${curl_opts[@]}" https://127.0.0.1:9446/healthz >/dev/null 2>&1 && echo true || echo false)

previous_ok=false
if [[ -x "$previous/axivow-sandbox-manager" && -x "$previous/axivow-sandbox-worker" \
      && -x "$previous/axivow-sandbox-netd" && -x "$previous/axivow-egress-gateway" ]]; then
  previous_ok=true
fi

conclusion="blocked"
if [[ "$manager_proc" == true && "$worker_proc" == true \
      && "$manager_health" == true && "$worker_health" == true \
      && "$queue_drained" == true && "$boxes_drained" == true && "$previous_ok" == true ]]; then
  conclusion="safe_to_rollback"
elif [[ "$manager_proc" == false && "$worker_proc" == false ]]; then
  conclusion="inconsistent"
fi

printf '{"manager_process":%s,"worker_process":%s,"manager_health":%s,"worker_health":%s,"queue_drained":%s,"queue_check":"%s","sandboxes_drained":%s,"sandboxes_check":"%s","previous_release":%s,"conclusion":"%s"}\n' \
  "$manager_proc" "$worker_proc" "$manager_health" "$worker_health" "$queue_drained" "$queue_check" "$boxes_drained" "$boxes_check" "$previous_ok" "$conclusion"

[[ "$conclusion" == "safe_to_rollback" ]] || exit 3
```

- [ ] **Step 2: 写升级/回滚文档**

必须包含：

- 升级前检查：Kata 节点的 preflight（runc 节点跳过 KVM/Kata 项）、Manager/Worker 健康、数据库备份、上一发布版本二进制归档。
- 升级步骤：排空 `sandbox_tasks` 与 `sandbox.sandboxes` 中所有非终态 Task/Session/Persistent → 停止 Worker → 停止 Manager → 替换二进制与配置 → 启动 Manager → 启动 Worker → 提交一次评估验证证据。
- 回滚步骤：用 `sandbox-rollback-check.sh --previous-release <dir> --psql-dsn <dsn> --ca-file <ca> --cert-file <cert> --key-file <key>` 确认可回退 → 停止 Worker/Manager → 还原上一发布版本二进制与配置 → 启动 → 验证 Task 评估。
- 横向扩容：新增节点按对应 profile 的交付流程准备（Kata 或 runc），启动 Worker 并注册 `task/session/persistent/egress` 与 `kata`/`runc` 中实际可用的能力；Manager 自动纳入调度，不需要改 Backend 配置。
- 数据兼容：`sandbox` schema 只增不改；回退版本必须能读取当前 schema；不兼容变更需单独迁移计划。
- 禁止事项：不得删除 `sandbox` schema 作为“回滚”；不得把请求的 Kata 静默降级为 runc 或旧 `axivow-sandbox-runner`（已删除）；runc 只作为显式选择保留。

- [ ] **Step 3: 演练记录**

`docs/operations/sandbox-rollback-drill.md` 记录：日期、环境、操作人、每步命令与结果、耗时、发现的问题、是否可回滚。未执行时写“未执行”，不得填假时间。

- [ ] **Step 4: 验证脚本**

Run: `bash -n scripts/sandbox-rollback-check.sh`
Run: `scripts/sandbox-rollback-check.sh --previous-release /tmp/axivow-prev-release`
Run（节点上带 mTLS）: `scripts/sandbox-rollback-check.sh --previous-release /tmp/axivow-prev-release --psql-dsn "$DSN" --ca-file /etc/axivow/tls/ca.pem --cert-file /etc/axivow/tls/rollback-cert.pem --key-file /etc/axivow/tls/rollback-key.pem`
Expected: 本地无 Manager/Worker 时输出 `inconsistent`，不是伪成功；在验收节点按文档执行并记录；缺少证书时健康项为 false，结论必须是 `blocked` 或 `inconsistent`。

- [ ] **Step 5: 提交**

```bash
git add docs/operations/sandbox-runtime.md docs/operations/sandbox-migration-rollback.md scripts/sandbox-rollback-check.sh docs/operations/sandbox-rollback-drill.md docs/architecture/deployment.md
git commit -m "docs(sandbox): add operations runbook and rollback drill"
```

---

### Task 9: Phase 3 最终门禁与状态

**Files:**
- Create: `docs/architecture/sandbox-runtime-phase-3-status.md`

- [ ] **Step 1: 逐项核对交付物**

状态文档必须逐项列出用户要求并提供证据链接：

| 交付物 | 证据 |
| --- | --- |
| 现状审计 | `sandbox-runtime-audit.md` |
| 新架构设计 | `sandbox-runtime-architecture.md` |
| 新旧差异 | 审计第 9 节 + 设计第 3/9/13 节 |
| 完整代码 | 三个 Phase 的计划与对应提交 |
| 节点部署脚本/配置 | `deployments/sandbox-node/`、`scripts/sandbox-node-preflight.sh`（`--profile kata|runc|all`）；runc 节点沿用同一 Worker，`runtimes: ["runc"]` |
| Worker 部署文档 | `docs/operations/sandbox-runtime.md` |
| Egress 配置方案 | 设计第 6.4/11.3 节 + Phase 2 实现 |
| API 文档 | `api/openapi/axivow.yaml` + 设计第 7 节 |
| 前端管理页 | Sandbox 列表/详情、文件/网络、Worker、Egress |
| 自动化测试 | 单元/集成 + `test/sandbox/` |
| 安全/性能报告 | `docs/security/`、`docs/performance/`，按真实执行填写 |
| 部署/运维手册 | `docs/operations/` |
| 迁移/回滚方案与演练 | `docs/operations/sandbox-migration-rollback.md`、演练记录 |

- [ ] **Step 2: 运行完整验证**

Run: `go test ./backend/...`
Run: `go vet ./backend/...`
Run: `cd frontend && npm run lint`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Run: `make build-agent && make build-backend && make build-worker && make build-sandbox-manager && make build-sandbox-worker && make build-sandbox-netd && make build-egress-gateway`
Expected: PASS；任何失败如实写入状态文档，不勾选完成。

- [ ] **Step 3: 真实节点项**

Run（有对应节点时；Kata 用例需 KVM 节点，runc 用例需声明 `runc` 的节点）:
`go test -tags sandboxacceptance ./test/sandbox -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -v`
`go test -tags sandboxperf ./test/sandbox -run TestPerf -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -v`
Expected: 结果写入安全/性能报告；无节点时明确“未执行”。

- [ ] **Step 4: 提交**

```bash
git add docs/architecture/sandbox-runtime-phase-3-status.md
git commit -m "docs(sandbox): add phase3 status and acceptance evidence"
```

---

## Phase 3 完成定义

1. Skill 检测页显示 Runtime、内核（Kata Guest / runc 宿主）、Worker、隔离模式、资源使用、网络尝试与销毁状态；缺失字段明确“未上报”。
2. Worker 视图显示节点健康、各 runtime 状态、容量与心跳；仅 runc 的节点明确标注“共享内核、无 microVM”，不得显示为 Kata 节点。
3. Egress Policy 页面可查看/编辑域名与端口白名单，无法自助放通内部 CIDR。
4. Manager/Worker/Gateway 指标可抓取，标签有界且不泄露敏感信息。
5. 安全验收矩阵在真实节点执行并留证（Kata 用例需 KVM 节点，runc 用例需 runc 节点）；没有对应节点时 Phase 3 不得标记完成，只能报告阻塞项与未执行清单。
6. 性能报告给出真实冷启动/销毁/并发/文件上传数据；未测项明确标注为缺口，不能把未测写成通过。
7. 升级与回滚演练记录完整；回滚目标为上一发布版本（Kata 与 runc 节点同一 Worker 版本），检查脚本不伪造成功。
8. 最终状态文档逐项对应交付物，未验证项不写成已通过。
9. 生产环境已完成旧 Runner 下线与 Manager/Worker 上线（Kata 默认、runc 按部署开关可选），记录变更单与回滚点；仓库与样例中不存在 `legacy_runner` 或 `sandbox.executor`。

## 全部计划的执行顺序

1. Phase 1：基础执行面与 Sandbox 列表/详情。
2. Phase 2：Session/Persistent、文件、网络与 Egress。
3. Phase 3：控制台扩展、指标、安全/性能验收、运维与回滚。

每个 Phase 结束后先跑该 Phase 的验证门禁，再进入下一阶段；不得跳过 Phase 1/2 的实机联调直接做 Phase 3 报告。
