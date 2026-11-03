# L4 VM 测试矩阵（骨架）

本目录是 L4 端到端 VM 测试矩阵的可编译骨架，用于固定清单格式、执行器契约和计划展开语义。**当前不连接真实 VM、不启动虚拟机、不执行安装命令**，只提供 DryRun 执行器和单元测试。

## 目录

```text
test/vm/
├── manifest/        # 清单类型、严格加载、校验、计划展开
├── runner/          # 执行器接口与 DryRun 实现
├── manifests/       # 示例清单
└── README.md        # 本文
```

## 清单格式

顶层 schema 固定为 `axivow.vm-matrix/v1`。每个 target 包含：

| 字段 | 说明 |
| --- | --- |
| `id` | 目标唯一标识，加载后由 `Validate` 检查重复 |
| `os` | `darwin`、`windows`、`linux` |
| `version` | 系统版本，字符串 |
| `arch` | `arm64`、`amd64` |
| `runner` | `tart`、`parallels`、`ssh`、`winrm`、`local` |
| `image` | 基础镜像或 VM 模板标识 |
| `package` | 安装包路径模板，例如 `build/axivow-agent-<version>.pkg` |
| `layers` | 非空，取值 `install`、`upgrade`、`uninstall`、`service`、`permissions` |
| `env` | 非敏感测试环境变量映射 |

`package` 中的 `<version>` 是占位符，当前骨架不会替换、下载或校验该路径。

清单使用仓库内约定的 YAML 子集，由 `manifest` 包自带解析器读取，不引入第三方 YAML 依赖：

- 支持缩进映射、块序列、普通标量、单引号/双引号标量、整行注释和行尾注释；
- 不支持锚点、别名、流式集合（`[]`/`{}`）、块标量（`|`/`>`）和多文档；
- 未知字段、重复键、类型错误会在 `Load` 阶段报错；
- 枚举、唯一性和必填项由 `Validate` 检查；
- `Plan(nil)` 按每个 target 声明的层顺序展开全部 job；`Plan(layers)` 按传入层顺序过滤，只保留 target 实际声明的层。

## 执行器

`runner.Executor` 是后续真实执行器的统一契约：

```go
type Executor interface {
    Name() string
    Run(ctx context.Context, job manifest.Job) (Result, error)
}
```

- 当前只实现 `DryRun`：返回 `Status: "skipped"`，把计划命令写入 `Logs`（如 `install build/axivow-agent-<version>.pkg on darwin/arm64 (tart)`），不执行任何系统命令。
- `runner.RunAll` 顺序执行 job；context 取消或任一 job 返回错误时停止，并返回已完成结果和错误。
- Tart、Parallels、SSH、WinRM、local 执行器，以及安装包分发、命令执行、日志回收和结果上报均未实现。

## L4 执行边界

以下为真实执行器落地时必须遵守的约束，不是当前已实现的能力：

- L4 只在专用 VM runner 上执行，禁止在开发机、日常办公机或真实用户环境本地安装 Agent。
- 每次 job 从不可变的黄金镜像/快照开始。并行任务使用独立 clone；串行任务使用快照恢复到干净状态。不得复用已被测试修改的 VM。
- job 结束（包括失败）后销毁或回滚实例；失败现场只保留脱敏日志和必要证据，不保留凭证。
- 自托管 runner 不接收不可信 PR 或 fork 代码；只运行受信任分支/流水线产出的制品。
- runner 使用最小权限、独立网络边界和短期凭证，不挂载生产 Backend 凭证或用户数据。
- 安装包来自受信任构建产物，执行前校验来源与摘要；`env` 只放非敏感测试开关。

## 未实现项

- 真实 Tart/Parallels/SSH/WinRM/local 执行器与连接管理；
- 快照创建、clone、回滚和清理；
- `<version>` 替换、安装包下载与摘要校验；
- 命令执行超时、重试、日志采集和结果持久化；
- CI 集成、并行调度和失败重试策略。

## 验证

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -w test/vm
go test ./test/vm/...
go vet ./test/vm/...
```
