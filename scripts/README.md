# 开发脚本

存放可重复执行的本地开发、打包和验证脚本。脚本失败时返回非零状态；凭据只从环境变量或受控 Secret 文件读取（本机值维护在 `CLAUDE.local.md`），不写入仓库。

## 部署

- `deploy-local.sh`：本地一键部署 Control Plane（生成缺失 secret → 自动同步最新 Agent 制品 → `docker compose up --build` → 健康检查 → 检查 api/worker/web/postgres 运行状态）。默认会同步仓库根目录 `agent-releases/` 的最新本地构建并合并发布索引；没有制品且具备 Go 工具链时自动构建。默认会检查宿主机依赖，在 Debian/Ubuntu 上用 apt 自动安装缺失的 Docker、Compose v2、Go 1.26.11、zip、python3/PyYAML 等；`--no-install-deps` 只检查不安装，`--check-deps` 检查后退出。选项：`--with-agent`（强制从源码打包全平台 Agent 制品，需 Go 工具链、`zip`、`tar`、`shasum`/`sha256sum`、`awk` 和 `python3`（PyYAML））、`--with-gateway`（生成 `gateway-control-token`、导出 `bundle.pub` 并启动可选 AI Security Gateway）、`--with-sandbox`（构建并部署单机 Skill 沙箱）、`--agent-bundle PATH`（导入已有发布包）、`--grpc-tls`（声明证书在代理终止、后端 gRPC 保持明文，安装脚本为 Agent 生成 TLS 配置）、`--secure-cookies`（HTTPS 访问控制台时设置 `session.cookies_secure: true`）、`--down`（停止并移除容器与网络，包含已启用的 Gateway/沙箱，保留数据卷）、`--project NAME`（仅改变卷/网络前缀，固定容器名意味着同机只能跑一个项目）、`--agent-version VER`。更新时需保持与首次部署相同的参数。示例：`bash scripts/deploy-local.sh --with-agent`、`bash scripts/deploy-local.sh --grpc-tls --secure-cookies`。
- `backup-control-plane.sh`：导出 PostgreSQL 自定义格式 dump 到 `out/backups/`（0600 + SHA-256）；`secrets/` 与 `install_state`、`models_config`、`release_uploads` 卷需单独备份。示例：`bash scripts/backup-control-plane.sh --project axivow`。
- `restore-control-plane.sh`：停止 api/worker/web，`pg_restore --clean` 后重启并检查健康；必须显式传 `--yes`。只恢复数据库，沿用现有 `compose.runtime.yaml` 和运行中的 Gateway/单机 Skill 沙箱配置，不修改 `secrets/` 与任何命名卷。示例：`bash scripts/restore-control-plane.sh --file out/backups/axivow-postgres-<时间戳>.dump --yes`。
- `upgrade-control-plane.sh`：先备份，再重建（默认 `--build`）或拉取并重建仅本地构建服务（`--pull`）后重启，最后检查服务状态；自动加载 `deployments/docker/compose.runtime.yaml` 保留 `--secure-cookies`/`--grpc-tls` 等配置，检测并重启已启用的单机 Skill 沙箱 Runner 与 Gateway；不会自动加载手工 `compose.production.yaml`。若修改 Skill 评估镜像 `Dockerfile.eval`，需用 `deploy-local.sh --with-sandbox` 重新部署以刷新评估镜像和 `skill-sandbox.runtime.yaml`。数据库迁移由 API/Worker 启动时自动执行。

## Agent 打包与发布

- `package-agent.sh [version]`：交叉构建 darwin/amd64、darwin/arm64、linux/amd64、linux/arm64、windows/amd64 制品，写入仓库根目录 `agent-releases/release-index.yaml`（`deploy-local.sh` 默认同步该目录）。固定 `GOTOOLCHAIN=go1.26.11`；未显式配置 `GOPROXY` 时使用 `goproxy.cn → 阿里云 goproxy → 官方代理` 的回退链；需要 Go 工具链、`zip`、`tar`、`shasum`（优先）或 `sha256sum`（回退）、`awk` 和 `python3`（PyYAML）。设置 `AXIVOW_RELEASE_SIGNING_KEY`（PEM 私钥）时用 `openssl` 生成 detached 签名；`AXIVOW_TARGETS`、`AXIVOW_RELEASE_DIR` 可覆盖目标与输出目录。设置 `AXIVOW_CODESIGN_IDENTITY`（如 `Developer ID Application: Axivow (TEAMID)`，或自托管环境自有的稳定证书）时，darwin 制品在归档前用该身份重签（identifier `com.axivow.agent`），并校验指定要求不是 cdhash；不设置时 darwin 制品只有 ad-hoc 签名，macOS 完全磁盘访问权限会在每次升级/替换后失效。签名身份放在专用 keychain 时，用 `AXIVOW_CODESIGN_KEYCHAIN`（keychain 路径）与 `AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE`（0600 密码文件）指定，脚本会先解锁再签名，避免 codesign 在构建时弹出交互授权。构建机不是 macOS（例如 Linux/ECS）时，可用官方 `rcodesign`（apple-codesign，验证基线 0.29.0）签名：设置 `AXIVOW_CODESIGN_TOOL=rcodesign`、`AXIVOW_CODESIGN_P12_FILE`（证书与私钥的 p12）和 `AXIVOW_CODESIGN_P12_PASSWORD_FILE`（0600）。p12 必须是传统 PKCS#12 加密（OpenSSL 3 用 `-legacy` 导出），证书需含 Code Signing EKU，否则 rcodesign 0.29.0 会误报密码错误或签名无法通过验证；Developer ID 身份默认使用 Apple 时间戳服务，自管证书默认禁用，可用 `AXIVOW_CODESIGN_TIMESTAMP_URL` 覆盖；hardened runtime 也只对 Developer ID 启用（macOS 27 上自签名 + runtime 的二进制会被 SIGKILL）。rcodesign 为可选发布工具，需自行固定版本并校验发布包 SHA-256。
- `package-agent-bundle.sh [version] [out_dir]`：调用 `package-agent.sh` 构建全平台制品并打包为 `axivow-agent-releases-<version>.tar.gz`（附 `.sha256`），供 `deploy-local.sh --agent-bundle` 导入或控制台上传。需要 Go 工具链、`tar`、`shasum`/`sha256sum`、`python3`（PyYAML）。示例：`bash scripts/package-agent-bundle.sh 1.0.0`。

## 验证与演练

- `vm-agent-verify.sh --host HOST --user USER`：macOS VM 上的 L2 只读验证（SSH/OS、`axivow-agent version`、服务运行、Hook JSON、helper、崩溃后重启、健康快照；`--purge` 额外验证卸载恢复）。凭据从 `AXIVOW_VM_PASSWORD`（配合 sshpass）或 ssh-agent/密钥读取；脚本不安装、不写 Axivow 配置。
- `vm-runtime-matrix.sh`：P5 全产品 adapter 边界矩阵，在专用 macOS VM 上用真实信封调用 `axivow-agent hook`，检查退出码、stdout 和本地事件 spool。
- `vm-real-client-block.sh`：真实 Claude Code 的 ToolGrant deny 阻断对照实验（allow 基线 → deny 阻断），只在 VM 临时 HOME 和 `/tmp` 目录运行。工具与数据授权（ToolGrant）已于 2026-12-05 从产品移除，该脚本仅保留为历史证据，不应作为现行能力验证。
- `vm-real-client-matrix.sh`：多客户端阻断矩阵，覆盖 Claude Code、Codex 真实 CLI，以及 Cursor、WorkBuddy 等客户端的静态接入证据。
- `vm-bypass-redteam.sh`：VM 运行时防护绕过红队矩阵（egress、helper fail-closed、Kill Switch、Hook 绕过）。
- `linux-egress-verify.sh [--image IMAGE] [--output-dir DIR] [--keep]`：在 privileged Linux 容器内验证 nftables egress 规则真实生效；需要 Docker，默认镜像 `ubuntu:24.04`。说明见 `test/vm/linux-egress/README.md`。
- `runtime-eval-gate.sh`：运行时检测评测的 CI/发布门禁，支持 `--tier`、`--repeat`、`--heldout`、`--verify-only`、`--prepare-config DIR` 等；需要可用的模型 YAML 配置与 Secret 文件引用。
- `rollout-drill.sh --backend URL`：运行时检测灰度 S1–S4 演练，仅用于 e2e 后端与测试数据库；需要 `curl`、`jq`、`docker`、`uuidgen`、`awk` 及容器内 `psql`。

## 数据获取

- `fetch-external-eval.sh [--out DIR] [--dataset ...]`：拉取固定 commit 的公开 Agent 安全基准并归一化为 JSONL，默认输出 `/tmp/axivow-external-eval`（归一化结果写入其 `normalized/` 子目录）；只读解析，不执行数据集内容。

## CI 辅助（`ci/`）

- `ci/agent-race.sh`：用 `-race` 跑并发密集 Agent 包，输出 `out/agent-race/race.json`；发现 DATA RACE 或测试失败即非零退出，需要 cgo。
- `ci/agent-bench.sh`：Agent 基准门禁，固定 runner 上默认 `BENCH_COUNT=10`；有基线时中位数回归 >15% 失败，无基线时 report-only。`BENCH_WRITE_BASELINE=1` 用于重取基线。
- `ci/gateway-bench.sh`：包装 `test/load/gateway/run.sh` 的 CI 入口，环境变量与参数见该脚本。
- `ci/gateway-soak.sh <url> <api-key> [duration] [rate] [gateway-pid]`：Gateway 持续负载 soak，并采样 gateway RSS/fd；会构建 `test/load/gateway/loadgen`。
- `ci/gateway-import-boundary.sh`：检查 Gateway 数据面未链接 PostgreSQL 驱动（pgx）。
- `ci/dsh.sh`：跨平台运行 DeepSeek Harness CLI（Windows 经 `cmd.exe` 转发）。
- `ci/dsh-e2e-posix.sh`：Linux/macOS runner 上的 DeepSeek Harness 真实验收（安装 DSH、注册 bundle、headless 会话、fail_closed 校验）。
- `ci/mock-deepseek.mjs`：CI 用 DeepSeek Messages 兼容 mock，默认 `MOCK_PORT=18765`。
- `ci/verify-dsh-state.mjs <state-dir>`：校验已安装 DeepSeek Harness 的集成状态目录与 bundle 文件。

## Gateway

- `gateway/smoke.sh`：Gateway `/livez`、`/readyz` 冒烟检查，提供 Key 时附带最小 chat 请求；环境变量 `BASE_URL`、`API_KEY_FILE`（优先）或 `API_KEY`、`MODEL`、`INSECURE=1`。示例：`BASE_URL=https://127.0.0.1:8443 scripts/gateway/smoke.sh`。
