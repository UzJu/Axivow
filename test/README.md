# 集成测试与测试数据

跨进程集成测试和测试数据放在这里。单元测试与 `agent/` 或 `backend/` 中被测 Go 包同目录；测试数据使用合成内容，不包含真实 Skill、会话正文或凭证。

`test/integration/` 当前直接承载各产品 hook 的黑盒用例与 Gateway 保留/分区验证脚本；当按边界拆分时，使用 `integration/agent-backend/`、`integration/gateway/`、`integration/assessment/` 子目录。

## 分层与目录

| 层 | 目录 | 内容 |
| --- | --- | --- |
| L2 | `test/integration/` | 构建真实 `axivow-agent`，隔离 HOME 后验证 install/uninstall、hook stdin/stdout、spool；不安装真实 AI 产品 |
| L2 | `test/osmatrix/` | 在 Ubuntu/Windows Server/macOS 托管 runner 上运行真实二进制、Hook、安装卸载和三平台服务生命周期 |
| L3 | `test/e2e/` | 安装指定版本的真实 AI 产品，指向 fake 模型端点，验证 hook 触发、阻断与事件上报 |
| L4 | `test/vm/` | OS × 架构 × 安装包 × 服务管理矩阵的清单、计划与执行器骨架 |
| 工具 | `test/tools/fakellm/` | Anthropic Messages 与 OpenAI Responses/Chat Completions 的进程内假模型端点 |
| 工具 | `test/tools/fakebackend/` | 进程内 gRPC 假 Control Plane：Welcome、事件 ACK、PolicySnapshot |
| 配置 | `test/matrix/` | 版本矩阵 `matrix.yaml`、下载锁定 `lock.json`、加载与计划展开 |

## 常用命令

```bash
make test             # 全部 Go 测试（L3 在缺少产品时跳过）
make test-integration # L2
make test-e2e         # L3
make test-vm          # L4 清单与 DryRun
```

## 真实客户端历史版本兼容性

兼容性判定、证据层级和新增 Hook 的回归要求见根目录 [CLAUDE.md](../CLAUDE.md#agent-hook-兼容性测试标准)。

在专用 Windows、macOS 或 Linux VM 中，从仓库根目录运行以下命令。需要 Python 3.9+ 和 `go.mod` 指定的 Go 工具链，Windows 上需要 Git for Windows。旧版 npm 安装需要 Node.js 和 npm。Windows PowerShell 可以用 `py -3` 替代 `python3`。

```bash
python3 scripts/claude-code-matrix.py --version 2.1.287 --version 2.1.309
python3 scripts/claude-code-matrix.py --from 2.1.287 --to 2.1.309 --resume
python3 scripts/claude-code-matrix.py --all --list > claude-versions.txt
python3 scripts/claude-code-matrix.py --versions-file claude-versions.txt --resume
```

`--all` 逐个测试官方 npm 登记中仍列出的正式版本。`--include-prerelease` 把预发布版本纳入清单。不指定版本时测试一次 `latest`。生成清单后，可在三台 VM 上使用同一份文件。需要分批时用 `--from`、`--to`，端点均包含。Windows 首次运行前确保 Git Bash 可用，自定义路径传 `--git-bash`。

脚本在 VM 内为每个版本准备独立的临时客户端和配置，使用本地假模型执行观察与自保护阻断用例。普通 Bash 命令应写出标记文件。向临时 HOME 下的 Axivow 自保护目录写入时，应返回拒绝、保留本地事件并阻止文件创建。Backend 注册、事件上报、Mods、Desktop 和 IDE 扩展另有覆盖需求。

默认报告在 `out/claude-code-matrix/<平台>/`。`summary.json` 汇总版本状态，每版另有 JSON 和可用的测试日志。遇到某个安装或测试失败时，脚本会继续后续版本，最后以非零状态退出。`--resume` 复用报告目录中同平台、同构建已通过的版本。三台 VM 没有 Go 时，可从宿主机为来宾交叉编译 `./agent/cmd/axivow-agent` 和 `go test -c ./test/e2e/claudecode`，再把两个文件通过 `--agent-bin`、`--test-bin` 一起传给脚本。

Codex、Hermes Agent、OpenClaw、Kilo Code、DeepSeek Harness 和 WorkBuddy Code CLI 走同一入口。支持 `--all`、`--from`、`--to`、`--versions-file` 和 `--resume`，报告按产品和平台存放。npm 产品建议使用 Node.js 24。Hermes 从官方 GitHub Release 对应的标签安装，需 Git 和 `uv`，由 `uv` 准备 Python 3.14。

```bash
python3 scripts/agent-version-matrix.py --product codex --version 0.166.0
python3 scripts/agent-version-matrix.py --product hermes --version 0.22.5
python3 scripts/agent-version-matrix.py --product openclaw --version 2026.10.9
python3 scripts/agent-version-matrix.py --product kilocode --version 7.8.18
python3 scripts/agent-version-matrix.py --product deepseek-harness --version 0.2.2-alpha.2
python3 scripts/agent-version-matrix.py --product workbuddy --version 2.190.0
python3 scripts/agent-version-matrix.py --product openclaw --all --list > openclaw-versions.txt
python3 scripts/agent-version-matrix.py --product all --resume
```

这些用例在临时 HOME 中调用 Axivow 安装入口，通过本地假模型让真实客户端执行写文件工具。报告分别检查正常写入、Axivow 工具事件，以及命中自保护时的决策记录和写入结果。每个矩阵结果以该版本实际返回的证据为准。

`--product all` 依次测试每个产品的官方最新发行版。追加 `--all` 可遍历各产品历史版本。Qoder 国际和国内版使用 `--product qoder`、`--product qoder-cn`，按版本检查 Axivow Hook 安装、卸载和用户配置保留，结果标记为 `integration_install`。Codex 的用户级 Hook 用例需要干净 VM；已有系统托管 Hooks 的 Linux 测试机可在私有挂载命名空间中运行。Codex ≥ 0.174.0 额外运行 `TestCodexLifecycleHooks`（子代理、压缩、中断、权限请求）；Claude Code ≥ 2.1.309 额外运行 `TestClaudeCodeLifecycleHooks`。

`python3 scripts/adapter-fixture-matrix.py` 可在专用 VM 离线回放全部 11 组 adapter 信封，默认报告写到 `out/adapter-fixtures.json`。它也覆盖 Cursor、Qoder 国际/国内版、WorkBuddy 和 Cline 的 Hook 输入与本地事件契约。报告标记为 `adapter_fixture`，真实客户端、GUI 和需要登录的功能以相应端到端结果为准。

`go test ./agent/internal/integration -run '^TestRegisteredHookEnvelopes$'` 检查全部已注册事件能通过对应产品的信封进入 Axivow 队列，适用于开发机和 CI。它使用合成信封，不启动真实客户端。

GitHub Actions 的 **AI client compatibility** 支持手动指定产品、版本或区间，也可用 `all` 并行跑每种可自动下载安装产品的最新版本，在三个托管 VM 上复用同一版本清单。每个平台分别上传真实版本报告与适配器回放报告，长历史建议拆成区间运行。

### Hook 审计

版本矩阵默认把每次 `AXIVOW_HOOK_EVIDENCE` JSON 汇总进报告，记录安装条目、证据层级和 Axivow 事件队列里的 Hook 计数。适用版本会运行 Claude Code 的生产 Settings、初始化、子代理、worktree 和技能 shell 用例。Hermes 会通过已安装的上游 shell 注册器派发逐事件样本，证据层级为 `native_dispatch`。Kilo Code 在隔离目录启动 Helper，验证会话和消息等异步事件。

在专用 VM 设置 `AXIVOW_TEST_CLAUDE_BIN`（绝对路径）和 `AXIVOW_TEST_CLAUDE_VERSION`（实际版本号），直接运行生产 Settings Hook 和 worktree 用例。Windows 另需设置 `AXIVOW_TEST_GIT_BASH`，worktree 用例在 Linux 和 macOS 运行。Claude Code 2.1.332 起可用 `AXIVOW_TEST_CLAUDE_SKILL_AUDIT=1` 测试技能加载时的 shell Hook。

```bash
AXIVOW_TEST_HOOK_EVIDENCE=1 go test -v ./test/e2e/claudecode \
  -run 'TestClaudeCode(ManagedHooks|LifecycleHooks|WorktreeCompatibility|SkillShellHook)$'
```

## 原则

- **默认不调用真实模型。** L3 通过 `test/tools/fakellm` 驱动真实 CLI；真实模型只保留少量手工冒烟。
- **一切状态隔离在 `t.TempDir()`。** 测试不得读写真实 `~/.claude`、`~/.codex` 或用户配置；测试结束应能断言原 home 未被修改。
- **产品缺失时的 skip 不等于通过。** 本地开发可以 skip；CI 矩阵层必须在声明要测的版本缺失时失败。现有的 `t.Skipf` 输出会注明原因。
- **结果语义诚实。** 只记录 `emitted_deny`、`emitted_redact`、`would_block`、`not_applied`、`unknown`；不得把“hook 已安装/已触发”写成“已阻断”。
- **fixture 随版本保留。** hook payload fixture 放在各 adapter 的 `testdata/hooks/`，新版本字段变化时新增版本区间目录，不覆盖旧 fixture。
- **L4 只在专用 VM 执行。** 不得在开发机安装系统服务；`test/vm` 的默认执行器是 `DryRun`，真实 SSH/WinRM 执行器后续实现。

> 运行时异步案件管线的 VM 真实验收入口见 [`vm/runtime-case/README.md`](vm/runtime-case/README.md)：它用真实 Agent 二进制和 Claude Code Hook 信封验证 spool → gRPC → 案件修订 → 影子/正式发布，并明确区分“直接调用 Hook”和“真实 Claude 进程执行 Hook”两种证据。

## 新增一个产品接入时的检查项

1. 在 `test/matrix/matrix.yaml` 声明产品、版本集合、hook 门槛与 e2e 协议。
2. 在 `test/e2e/<product>/` 增加真实版本测试，复用 `test/e2e/harness` 的版本探测与隔离环境。
3. 确认 fake 模型协议：Anthropic Messages、OpenAI Responses 或 Chat Completions。
4. 为该产品声明契约漂移来源（官方 schema、类型定义或 changelog）。
