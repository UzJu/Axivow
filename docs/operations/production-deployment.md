# Axivow 生产部署手册

- 状态：基于 0.8.40/0.8.41 实际部署验证
- 适用范围：单机 Docker Compose 部署 Control Plane（web/api/worker/postgres），以及 macOS/Windows/Linux 端点探针的签名、发布与升级
- 关联文档：[自托管容器部署架构](../architecture/deployment.md)、[Docker 部署说明](../../deployments/docker/README.md)、[Agent 分发与 Hooks](../architecture/agent-distribution-and-hooks.md)

本手册分两部分，部署顺序不能颠倒：

1. **先部署前后端（Control Plane）**，保证控制台、API 和 Agent gRPC 可用。
2. **再构建并发布签名后的探针制品**，最后在端点安装或升级。

> **最重要的变化**：macOS 探针必须使用固定证书身份签名。首次从旧的 ad-hoc 版本切换到签名版本时，每个端点需要重新授权一次“完全磁盘访问权限”；之后升级同一证书签名的版本不再需要重新授权。未签名的制品会在每次升级后丢失该权限。

## 一、前后端（Control Plane）部署

### 1.1 前置条件

- Linux 主机，Docker Engine + Compose v2。
- HTTPS 由 CLB、NGINX 或前置代理终止；控制台通过 HTTPS 域名访问。
- 宿主机端口：`80`（控制台与 REST 反代）、`9443`（Agent gRPC）。API 的 `8080` 不发布到宿主机。
- 准备持久化目录和 secret 目录的权限；不要把真实密钥提交到仓库。

### 1.2 部署命令

在仓库根目录执行：

```bash
cd /opt/Axivow
bash scripts/deploy-local.sh --secure-cookies
```

如果 Agent gRPC 也经过前置代理并以 TLS 对外、明文回源，追加 `--grpc-tls`：

```bash
bash scripts/deploy-local.sh --grpc-tls --secure-cookies
```

参数说明：

- `--secure-cookies` 设置 `session.cookies_secure: true`，会话 Cookie 只在 HTTPS 下回传。**只有浏览器通过 HTTPS 访问控制台时才启用**；纯 HTTP 本地访问不要加，否则无法保持登录。
- `--grpc-tls` 只声明“Agent 经代理使用 TLS”，后端 gRPC 监听仍为明文，安装脚本会为 Agent 生成 `grpc_tls.enabled: true`。证书由 CLB/前置代理管理，Axivow 不保存 TLS 证书或私钥。
- 启用这两个参数会生成 `deployments/docker/backend.runtime.yaml` 与 `compose.runtime.yaml`（均不入库）；不带参数重新部署会删除生成物并恢复默认明文配置。
- 首次运行会自动生成缺失的数据库密码和策略签名私钥；已存在的文件不会覆盖。
- 全新数据库首次登录按脚本提示使用初始管理员账号，并立即修改密码；已有数据库沿用现有账号。

### 1.3 验证

```bash
cd /opt/Axivow/deployments/docker
docker compose -p axivow ps
curl -fsS http://127.0.0.1/api/v1/health
```

注意：`/healthz` 会命中控制台 SPA 回退并返回 200，**不能**作为 API 健康检查。

浏览器通过配置的 HTTPS 域名打开控制台，确认能登录、页面能加载、`/api/v1/` 请求正常。

### 1.4 更新前后端

更新镜像或代码后重新执行同一命令：

```bash
bash scripts/deploy-local.sh --secure-cookies
```

API 和 Worker 启动时会自动执行数据库迁移。升级前先备份 PostgreSQL；单机 Compose 升级可能有短暂维护窗口，不承诺零停机。数据库迁移不可逆时不要只回退旧镜像。

## 二、探针（Agent）签名、打包与发布

### 2.1 为什么必须签名

macOS 把“完全磁盘访问权限”绑定到二进制的代码签名指定要求。Go 构建的 darwin 制品默认只有 linker ad-hoc 签名，指定要求是 `cdhash`；升级替换二进制后 cdhash 变化，已授权权限立即失效。用固定证书重签后，指定要求变为证书型：

```text
identifier "com.axivow.agent" and certificate root = H"<证书 SHA-1>"
```

它与二进制内容无关，因此同一证书签名的后续版本升级后权限继续有效。

### 2.2 一次性准备：证书和 p12

在构建机（ECS）执行，私钥只留在构建机：

```bash
sudo install -d -m 0700 -o "$USER" /etc/axivow/signing
cd /etc/axivow/signing

openssl req -x509 -newkey rsa:3072 -sha256 -days 3650 -nodes \
  -keyout agent-signing.key.pem \
  -out agent-signing.cert.pem \
  -subj "/CN=Axivow Agent Code Signing/O=Axivow" \
  -addext "keyUsage=critical,digitalSignature" \
  -addext "extendedKeyUsage=critical,codeSigning" \
  -addext "basicConstraints=critical,CA:false"

openssl rand -base64 32 | tr -d '\n' > agent-signing.pass
chmod 600 agent-signing.key.pem agent-signing.pass

openssl pkcs12 -export -legacy \
  -inkey agent-signing.key.pem -in agent-signing.cert.pem \
  -out agent-signing.p12 -passout file:agent-signing.pass
chmod 600 agent-signing.p12
```

约束：

- 必须是**单证书自签名**，不要使用“内部 CA + 叶子证书”的 p12；rcodesign 0.29.0 会生成不可验证的 CMS 签名。
- 证书必须带 `Extended Key Usage: Code Signing`，否则 macOS 校验报 `Invalid Key Usage for policy`。
- 必须用 `-legacy` 导出 p12；OpenSSL 3 默认的 AES/PBES2 格式 rcodesign 读不了，会误报“密码错误”。
- 证书有效期建议 5–10 年。换证会导致所有端点重新授权一次。

核对证书：

```bash
openssl x509 -in agent-signing.cert.pem -noout -subject -dates -text \
  | grep -A2 -E 'Key Usage|Basic Constraints'
openssl pkcs12 -legacy -in agent-signing.p12 \
  -passin file:agent-signing.pass -noout -info
```

### 2.3 安装 rcodesign（Linux/ECS）

固定使用 apple-codesign 0.29.0。先确认架构：

```bash
uname -m
```

x86_64：

```bash
cd /tmp
ASSET=apple-codesign-0.29.0-x86_64-unknown-linux-musl.tar.gz
EXPECTED=dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002
URL="https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign/0.29.0/${ASSET}"

for P in "https://ghproxy.net/" "https://gh-proxy.com/" "https://ghfast.top/" "https://mirror.ghproxy.com/"; do
  echo "trying $P"
  if curl -fL --connect-timeout 10 --max-time 300 -o "$ASSET" "${P}${URL}"; then break; fi
done

[ "$(sha256sum "$ASSET" | awk '{print $1}')" = "$EXPECTED" ] || {
  echo "checksum mismatch"; exit 1; }

tar -xzf "$ASSET"
sudo install -m 0755 apple-codesign-0.29.0-x86_64-unknown-linux-musl/rcodesign /usr/local/bin/rcodesign
rcodesign --version
```

aarch64 把 `ASSET` 换成 `apple-codesign-0.29.0-aarch64-unknown-linux-musl.tar.gz`，校验值换成：

```text
4af92c87ddf52f5f2d1258a3b4e56c7dcb8f1b2468df744976c5f139e031961f
```

代理只负责传输，校验值必须使用上面固定的值，不要使用代理站点提供的 `.sha256` 文件。GitHub 完全不可达时，也可以在有网络的机器下载后 `scp` 到 ECS，再核对同一校验值。

### 2.4 构建签名制品

**版本号必须大于端点当前版本**，否则不会触发升级。例如端点为 0.8.40，发布 0.8.41。

```bash
cd /opt/Axivow

export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"
export AXIVOW_CODESIGN_IDENTITY="Axivow Agent Code Signing"
export AXIVOW_CODESIGN_TOOL=rcodesign
export AXIVOW_CODESIGN_P12_FILE=/etc/axivow/signing/agent-signing.p12
export AXIVOW_CODESIGN_P12_PASSWORD_FILE=/etc/axivow/signing/agent-signing.pass

bash scripts/package-agent.sh 0.8.41
```

关键点：

- `AXIVOW_RELEASE_DIR` **必须 `export`**。只写成 `AXIVOW_RELEASE_DIR=...` 是当前 shell 变量，子进程读不到，脚本会回退到默认的 `/opt/Axivow/agent-releases`，Docker 容器看不到，控制台也就不会出现新版本。
- 也可以写成一次性环境变量：
  `AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases" bash scripts/package-agent.sh 0.8.41`
- `AXIVOW_CODESIGN_IDENTITY` 不要以 `Developer ID Application:` 开头。自签名证书使用普通名称；以该前缀开头会启用 hardened runtime 和 Apple 时间戳，macOS 27 上会被直接 SIGKILL。
- 自管证书默认禁用时间戳；不要手工设置 `AXIVOW_CODESIGN_TIMESTAMP_URL`。

成功输出应包含：

```text
Signed with rcodesign (Axivow Agent Code Signing, timestamp=none)
==> Done: /opt/Axivow/deployments/docker/agent-releases/release-index.yaml
```

### 2.5 验证制品

检查发布目录和索引：

```bash
ls -l deployments/docker/agent-releases/axivow-agent-0.8.41-*
grep -n -A7 'version: 0.8.41' deployments/docker/agent-releases/release-index.yaml | head -40
```

darwin 两个架构应为：

```yaml
signing_identity: Axivow Agent Code Signing
```

linux/windows 条目保持 `local-unsigned`，属正常。

在 ECS 上计算证书根哈希：

```bash
openssl x509 -in /etc/axivow/signing/agent-signing.cert.pem -outform der | sha1sum
```

在 Mac 或测试 VM 上检查任意 darwin 制品：

```bash
scp root@<ECS公网IP>:/opt/Axivow/deployments/docker/agent-releases/axivow-agent-0.8.41-darwin-arm64.tar.gz /tmp/
cd /tmp && tar -xzf axivow-agent-0.8.41-darwin-arm64.tar.gz
codesign -d -r- axivow-agent-0.8.41-darwin-arm64
```

期望：

```text
designated => identifier "com.axivow.agent" and certificate root = H"<上面的 sha1sum>"
```

如果仍是 `cdhash H"..."`，停止发布。

### 2.6 发布到控制面

Backend 每次请求都会重新读取 `release-index.yaml`，把制品写入 `deployments/docker/agent-releases` 后**不需要重启容器**。刷新控制台即可看到新版本。

也可以通过控制台上传发布包（`POST /api/v1/agent-releases`，需要 `agent_releases:write` 权限），上传条目会覆盖同 version/os/arch 的只读目录条目。

## 三、端点升级与完全磁盘访问权限

### 3.1 首次切换到签名版本

从旧 ad-hoc 版本升级到签名版本后，每个端点需要**重新授权一次**：

1. 打开“系统设置 → 隐私与安全性 → 完全磁盘访问权限”。
2. 如果 `/opt/axivow/axivow-agent` 已在列表中且开关是开的，先移除再重新添加；旧条目绑定的是旧二进制 cdhash，可能显示开启但实际不匹配。
3. 重启服务：

```bash
sudo launchctl bootout system/com.axivow.agent 2>/dev/null || true
sudo launchctl bootstrap system /Library/LaunchDaemons/com.axivow.agent.plist
```

4. 确认日志：

```bash
grep full_disk_access /var/log/axivow-agent.log | tail -3
```

出现 `full_disk_access_granted` 即完成。

### 3.2 后续升级

同一证书签名的后续版本升级**不需要**重新授权。升级后执行：

```bash
/opt/axivow/axivow-agent version
codesign -d -r- /opt/axivow/axivow-agent
grep full_disk_access /var/log/axivow-agent.log | tail -1
```

期望：版本号更新，指定要求仍是同一个 `certificate root = H"<证书 SHA-1>"`，日志仍为 `full_disk_access_granted`。

### 3.3 全量推送

先在一个端点完成“首次重授权 + 再升级一次”的验收，再灰度、全量推送。所有端点第一次从 ad-hoc 切到签名版都需要重新授权一次；之后同一证书的升级不再需要。

## 四、验收清单

- [ ] 控制台通过 HTTPS 可登录，`/api/v1/health` 返回正常。
- [ ] 发布索引中的 darwin 条目 `signing_identity` 为签名身份。
- [ ] darwin 制品的 `codesign -d -r-` 为证书型要求，不是 `cdhash`。
- [ ] 端点升级后 `axivow-agent version` 为新版本。
- [ ] 首次切换签名版后完成一次完全磁盘访问授权。
- [ ] 再升级一个同证书版本，未重新授权，日志仍为 `full_disk_access_granted`。
- [ ] 证书、私钥、p12 和密码文件已备份，权限为 0600，未进入仓库。

## 五、常见问题

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 控制台看不到新版本 | `AXIVOW_RELEASE_DIR` 未 `export`，制品写到了默认 `agent-releases/` | 用 `export` 重新构建到 `deployments/docker/agent-releases` |
| 端点不升级 | 版本号没有增加 | 使用高于端点当前版本的新版本号 |
| rcodesign 报 `incorrect password` | p12 使用 OpenSSL 3 默认加密 | 用 `openssl pkcs12 -export -legacy` 重新导出 |
| macOS 报 `Invalid Key Usage for policy` | 证书缺少 Code Signing EKU | 重新生成带 `extendedKeyUsage=critical,codeSigning` 的证书 |
| 签名制品在 macOS 27 启动即被杀 | 自签名证书启用了 hardened runtime | 身份名不要以 `Developer ID Application:` 开头 |
| 升级后 FDA 仍然 denied | 首次从 ad-hoc 切换，或制品仍是 cdhash | 先核对 `codesign -d -r-`；证书型要求则重新授权一次 |
| 原地 `cp` 覆盖后进程被杀 | macOS 27 对同 inode 覆盖报 `OS_REASON_CODESIGNING` | 使用安装器或临时文件 + `mv` 原子替换 |
| rcodesign 签名校验失败 | p12 含 CA 证书链 | 改用单证书自签名 p12 |

## 六、安全与证书生命周期

- 私钥、p12 和密码文件只放在构建机的受控目录，权限 0600；不要提交仓库、同步到网盘或复制到运行环境。
- 备份证书和私钥。私钥丢失将无法为现有证书继续签名；证书到期或私钥泄露只能换证，换证会导致所有端点重新授权一次。
- 生产签名身份与自托管运行环境分离；签名机不运行端点业务。
- 不要使用 Developer ID 前缀模拟 Apple 身份；自管证书就用普通名称。
- 升级必须原子替换二进制；安装脚本和 Agent 自更新已使用临时文件 + `mv`，不要改成原地覆盖。
