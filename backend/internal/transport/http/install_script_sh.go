package httptransport

const installScript = `#!/bin/sh
# Axivow Agent 一键安装（macOS / Linux）
# 用法：curl -fsSL %[1]s/api/v1/install/agent.sh | sudo sh
# 采用“机器级 Service + 用户级集成”两层结构：
#   - 机器级服务持有设备令牌，写入共享策略缓存，并按 glob 汇总各用户事件 spool；
#   - 发起 sudo 的真实用户安装 Claude Code Hook，Hook 只读取共享策略缓存，
#     并把事件写入该用户自己的 spool；不为 root 安装 Hook。
# 说明：一次性注册码不经命令行参数、URL 或环境变量传入；脚本在终端以隐藏回显
#       方式读取（15 分钟、单次、单设备）。重装时先校验既有身份令牌，只有控制面
#       拒绝该令牌时才提示重新输入注册码并备份旧身份目录。注册码不写入 YAML 或
#       Agent 自身日志，安装成功后立即失效。
#       第一个位置参数是可选的受控用户安装配置（完整 agent.yaml）；非交互安装在
#       没有该文件时不会开启任何可选产品集成。
#       部署配置了发布公钥时校验签名，否则仅做 SHA-256 校验并在输出中明确说明。
set -eu

BASE_URL='%[1]s'
AGENT_BASE='%[2]s'
GRPC_ADDR='%[3]s'
RELEASE_PUBLIC_KEY='%[4]s'
GRPC_TLS_MODE='%[5]s'
INSTALL_DIR="${AXIVOW_INSTALL_DIR:-/opt/axivow}"
# 第 1 个位置参数：受控用户安装配置路径（可选）。
PRODUCT_CONFIG="${1:-}"

say() { printf '%%s\n' "$*"; }
die() { printf '错误：%%s\n' "$*" >&2; exit 1; }

need_root() {
  if [ "$(id -u)" -ne 0 ]; then
    die "请以 root 运行（curl -fsSL $BASE_URL/api/v1/install/agent.sh | sudo sh）"
  fi
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    die "需要 curl 或 wget"
  fi
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}';
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}';
  else die "缺少 sha256sum/shasum"; fi
}

need_root

os="$(uname -s | tr 'A-Z' 'a-z')"
case "$os" in
  darwin|linux) ;;
  *) die "暂不支持该操作系统：${os}（Windows 请使用 install.ps1）" ;;
esac
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "暂不支持该架构：$arch" ;;
esac

# 共享状态目录与用户级路径约定（与 Agent app/config 保持一致）：
#   共享策略缓存由机器级服务写入，权限 0644，用户 Hook 只读；
#   用户事件 spool 由该用户 Hook 写入，权限 0600，服务按 glob 汇总。
if [ "$os" = "darwin" ]; then
  state_dir='/Library/Application Support/Axivow'
  state_owner='root:wheel'
  spool_glob='/Users/*/.axivow/events.jsonl'
  homes_glob='/Users/*'
else
  state_dir='/var/lib/axivow'
  state_owner='root:root'
  spool_glob='/home/*/.axivow/events.jsonl'
  homes_glob='/home/*'
fi
identity_dir="$state_dir/identity"
policy_cache="$state_dir/policy-cache.json"
fallback_spool="$state_dir/agent-events.jsonl"
mods_state="$state_dir/mods-bridge.json"

say "==> 解析 Axivow Agent 最新发布（${os}/${arch}）"
meta="$(mktemp)"
# 按平台解析最新版本：不能用全局最高版本过滤，否则某平台先发布时，
# 其余平台的一键安装会因该版本没有对应制品而失败。
download "$BASE_URL/api/v1/agent-releases?os=$os&arch=$arch" "$meta"
expected="$(grep -o '"file_sha256":"[0-9a-f]*"' "$meta" | head -n1 | cut -d'"' -f4)"
artifact="$(grep -o '"artifact":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
version="$(grep -o '"version":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
sig="$(grep -o '"file_signature":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
[ -n "$expected" ] && [ -n "$artifact" ] || die "该部署尚未发布 ${os}/${arch} 的 Agent 制品，请先在控制台或发布流水线发布"
rm -f "$meta"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
say "==> 下载制品 $artifact"
download "$BASE_URL/api/v1/agent-releases/$version/$os/$arch" "$tmp/artifact"
actual="$(sha256_of "$tmp/artifact")"
[ "$actual" = "$expected" ] || die "SHA-256 校验失败：期望 ${expected}，实际 ${actual}"

if [ -n "$RELEASE_PUBLIC_KEY" ]; then
  [ -n "$sig" ] || die "发布索引缺少 file_signature；该部署要求签名校验，拒绝安装"
  command -v openssl >/dev/null 2>&1 || die "需要 openssl 校验发布签名"
  printf '%%s' "$RELEASE_PUBLIC_KEY" > "$tmp/release.pem"
  if printf '' | base64 --decode >/dev/null 2>&1; then
    printf '%%s' "$sig" | base64 --decode > "$tmp/artifact.sig"
  else
    printf '%%s' "$sig" | base64 -D > "$tmp/artifact.sig"
  fi
  openssl dgst -sha256 -verify "$tmp/release.pem" -signature "$tmp/artifact.sig" "$tmp/artifact" >/dev/null \
    || die "发布制品签名校验失败"
  say "==> 发布签名校验通过"
else
  say "警告：部署未配置发布公钥，仅校验 SHA-256；生产环境应配置 agent_releases.public_key_file"
fi

say "==> 校验通过，安装到 $INSTALL_DIR"
mkdir -p "$INSTALL_DIR" /etc/axivow
case "$artifact" in
  *.tar.gz) tar -xzf "$tmp/artifact" -C "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch" ;;
  *.zip) unzip -q -o "$tmp/artifact" -d "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch.exe" ;;
  *) die "未知制品格式：$artifact" ;;
esac
[ -f "$bin" ] || die "制品 $artifact 中未找到二进制 $(basename "$bin")"
# 原子替换：直接覆盖运行中的二进制在 Linux 上会 ETXTBSY；同目录 rename 只替换 inode，
# 运行中的服务继续使用旧文件直到重启，升级时不会中断或失败。
install -m 0755 "$bin" "$INSTALL_DIR/.axivow-agent.new"
mv -f "$INSTALL_DIR/.axivow-agent.new" "$INSTALL_DIR/axivow-agent"

say "==> 准备共享状态目录 $state_dir"
mkdir -p "$state_dir"
chown "$state_owner" "$state_dir"
chmod 0755 "$state_dir"

allow_plaintext=''
case "$AGENT_BASE" in
  http://127.0.0.1*|http://localhost*|http://\[::1\]*) ;;
  http://*)
    allow_plaintext='  allow_plaintext: true'
    say "警告：控制平面为明文 HTTP（${AGENT_BASE}）；安装配置将允许明文传输注册码与设备令牌，仅限实验环境。"
    ;;
esac

# gRPC 控制流模式由 Backend 按实际 backend.grpc_tls.enabled 决定：
#   loopback：回环地址，省略 grpc_tls，由 Agent 缺省推导为明文；
#   tls：后端 gRPC 已启用服务端 TLS；
#   insecure：后端仍是明文 gRPC 或控制平面为明文 HTTP，必须显式 allow_insecure。
grpc_tls_block=''
case "$GRPC_TLS_MODE" in
  loopback) ;;
  insecure)
    grpc_tls_block='  grpc_tls:
    enabled: false
    allow_insecure: true'
    printf '错误：本次安装的 gRPC 控制流不加密（已写入 allow_insecure: true），设备令牌会明文传输。仅限实验环境。\n' >&2
    ;;
  *)
    grpc_tls_block='  grpc_tls:
    enabled: true
    # ca_file: "/etc/axivow/grpc-ca.pem" # 如后端使用私有 CA；为空时使用系统根证书'
    ;;
esac

if [ -f /etc/axivow/agent.yaml ]; then
  say "==> 保留既有守护进程配置 /etc/axivow/agent.yaml"
else
  say "==> 写入守护进程配置 /etc/axivow/agent.yaml"
  cat > /etc/axivow/agent.yaml <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR"
$allow_plaintext
$grpc_tls_block
state:
  identity_dir: "$identity_dir"
  policy_cache_file: "$policy_cache"
  event_spool_file: "$fallback_spool" # 服务自身兜底 spool
  event_spool_glob: "$spool_glob"     # 汇总各用户的 Hook spool
discovery:
  user_homes_glob: "$homes_glob"
YAML
fi
chmod 0755 /etc/axivow
chmod 0600 /etc/axivow/agent.yaml

# 以隐藏回显方式读取一次性注册码。注册码只经 stdin 管道交给 enroll，
# 绝不进入命令行参数、环境变量或 URL（避免出现在进程列表与 shell 历史）。
prompt_enrollment_code() {
  CODE=''
  printf '\n请粘贴一次性注册码（控制台「端点 → 注册并安装 Agent」生成），输入不回显：\n'
  # [ -r /dev/tty ] 只检查节点权限；无控制终端时 open 仍会失败，因此在子 shell
  # 里实际打开一次，失败则回退到 stdin（支持通过管道传入注册码）。
  if ( : < /dev/tty ) 2>/dev/null; then
    stty_saved=$(stty -g 2>/dev/null || true)
    if [ -n "$stty_saved" ]; then
      # 读取失败、EOF 或中断时也恢复终端回显；同时保留临时目录清理。
      trap 'stty "$stty_saved" 2>/dev/null || true; rm -rf "$tmp"' EXIT
      trap 'stty "$stty_saved" 2>/dev/null || true; exit 130' INT TERM HUP
      stty -echo 2>/dev/null || true
    fi
    read -r CODE < /dev/tty || CODE=''
    if [ -n "$stty_saved" ]; then
      stty "$stty_saved" 2>/dev/null || true
      trap 'rm -rf "$tmp"' EXIT
      trap - INT TERM HUP
    fi
    printf '\n'
  else
    read -r CODE || CODE=''
  fi
  [ -n "$CODE" ] || die "未提供注册码（请在终端交互执行安装脚本）"
}

identity_registered() {
  [ -s "$identity_dir/agent_token" ] && [ -s "$identity_dir/installation.id" ]
}

# 已注册的端点重跑安装脚本只做升级：先校验既有令牌，失效才备份旧身份并重新注册。
if identity_registered; then
  say "==> 检测到已注册的设备身份，校验既有令牌"
  if "$INSTALL_DIR/axivow-agent" verify --config /etc/axivow/agent.yaml; then
    say "==> 令牌有效，跳过注册（仅升级）"
  else
    say "警告：既有设备身份令牌已被控制面拒绝（过期、撤销或端点已删除）。"
    prompt_enrollment_code
    backup="$identity_dir.bak.$(date +%%Y%%m%%d%%H%%M%%S)"
    mv "$identity_dir" "$backup" || die "无法备份旧身份目录 $identity_dir"
    mkdir -p "$identity_dir"
    say "==> 重新注册设备"
    if printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml; then
      say "旧身份已备份到 $backup；令牌仅保存在端点本机（身份目录，权限 0600），控制台不回显。"
    else
      rm -rf "$identity_dir"
      mv "$backup" "$identity_dir" 2>/dev/null || true
      die "重新注册失败，已恢复旧身份目录"
    fi
  fi
else
  prompt_enrollment_code
  say "==> 注册设备"
  if ! printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml; then
    die "注册失败"
  fi
  say "令牌仅保存在端点本机（身份目录，权限 0600），控制台不回显。"
fi

# Keep startup recovery independent of the binary being tested. Each pending
# marker allows one candidate start. On the next service start restore the
# previous binary before executing anything from the candidate.
cat > "$INSTALL_DIR/.axivow-launch.new" <<'STARTUP'
#!/bin/sh
set -eu
target=$1
shift
pending="$target.pending"
attempt="$target.attempt"
if [ -f "$pending" ] && [ -f "$target.previous" ]; then
  if cmp -s "$pending" "$attempt"; then
    cp -p "$target.previous" "$target.restore"
    mv -f "$target.restore" "$target"
    mv -f "$pending" "$target.rolled-back"
    rm -f "$attempt"
    echo 'Axivow: candidate exited before confirming readiness; restored previous binary' >&2
  else
    cp "$pending" "$attempt.new"
    mv -f "$attempt.new" "$attempt"
  fi
fi
exec "$target" "$@"
STARTUP
chmod 0755 "$INSTALL_DIR/.axivow-launch.new"
mv -f "$INSTALL_DIR/.axivow-launch.new" "$INSTALL_DIR/axivow-launch"

say "==> 安装系统服务"
# 服务未注册/未 active 是安装失败，不能只告警后打印“安装完成”。
service_ok=1
if [ "$os" = "darwin" ]; then
  plist=/Library/LaunchDaemons/com.axivow.agent.plist
  cat > "$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.axivow.agent</string>
  <key>ProgramArguments</key><array>
    <string>$INSTALL_DIR/axivow-launch</string><string>$INSTALL_DIR/axivow-agent</string><string>run</string>
    <string>--config</string><string>/etc/axivow/agent.yaml</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/var/log/axivow-agent.log</string>
  <key>StandardErrorPath</key><string>/var/log/axivow-agent.log</string>
</dict></plist>
PLIST
  chown root:wheel "$plist"; chmod 0644 "$plist"
  agent_log=/var/log/axivow-agent.log
  # 首次安装时 launchd 尚未创建日志文件；先确保可读，避免重定向错误打断输出。
  [ -e "$agent_log" ] || : >> "$agent_log" 2>/dev/null || true
  log_before=$(wc -l < "$agent_log" 2>/dev/null || echo 0)
  launchctl bootout system/com.axivow.agent 2>/dev/null || true
  # bootout is asynchronous: retry bootstrap until launchd releases the old job,
  # otherwise re-installation fails with "Input/output error" and leaves the
  # previous job (bound to the old binary's signature) in place.
  tries=0
  until launchctl bootstrap system "$plist" 2>/dev/null; do
    tries=$((tries+1))
    if [ "$tries" -ge 5 ]; then
      launchctl load -w "$plist" 2>/dev/null || say "警告：无法注册 com.axivow.agent，请检查 $plist 后手动 load。"
      break
    fi
    sleep 1
  done
  if launchctl print system/com.axivow.agent >/dev/null 2>&1; then
    # 重装/升级兜底：已注册时强制重启，确保运行的是刚替换的二进制。
    launchctl kickstart -k system/com.axivow.agent 2>/dev/null || say "警告：launchctl kickstart 失败，请手动重启 com.axivow.agent。"
  else
    service_ok=0
    say "错误：com.axivow.agent 未处于已注册状态，Agent 不会自动启动。请检查 $plist 后重新运行安装脚本。"
  fi
else
  unit=/etc/systemd/system/axivow-agent.service
  mkdir -p /etc/systemd/resolved.conf.d
  cat > "$unit" <<UNIT
[Unit]
Description=Axivow Endpoint Agent
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=300
StartLimitBurst=10

[Service]
ExecStart=$INSTALL_DIR/axivow-launch $INSTALL_DIR/axivow-agent run --config /etc/axivow/agent.yaml
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
RuntimeDirectory=axivow
RuntimeDirectoryMode=0755
# 可选/可能不存在的路径必须加 "-" 前缀：systemd 会忽略缺失项，而不会以
# 226/NAMESPACE 拒绝启动。安装器会创建 /var/lib/axivow、/etc/axivow 与
# $INSTALL_DIR；/etc/hosts 由系统保证存在。
ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts -/etc/resolv.conf -/etc/systemd/resolved.conf.d $INSTALL_DIR
MemoryMax=1G

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0644 "$unit"
  systemctl daemon-reload
  systemctl enable axivow-agent.service
  # 旧单元可能已因连续启动失败触发 StartLimit 而处于 failed；先清除失败
  # 状态，否则 restart 会被拒绝，升级后仍跑旧二进制。
  systemctl reset-failed axivow-agent.service || true
  # restart 对未运行单元等价启动，对已运行单元真正重启（升级后不再跑旧二进制）。
  systemctl restart axivow-agent.service
  if ! systemctl is-active --quiet axivow-agent.service; then
    service_ok=0
    say "错误：axivow-agent.service 未处于 active 状态，请执行 systemctl status axivow-agent 查看原因。"
  fi
fi

# 解析发起 sudo 的真实用户。sudo 下 $HOME 是 root 的，不能用于定位用户 home。
resolve_user_home() {
  case "$os" in
    darwin)
      dscl . -read "/Users/$1" NFSHomeDirectory 2>/dev/null | awk 'NR == 1 { print $2 }'
      ;;
    linux)
      if command -v getent >/dev/null 2>&1; then
        getent passwd "$1" | cut -d: -f6
      else
        awk -F: -v u="$1" '$1 == u { print $6 }' /etc/passwd
      fi
      ;;
  esac
}

# 逐产品核对安装结果。设备注册、服务启动与各产品集成分开报告：没有任何支持
# 产品也代表端点注册成功，不能用 Claude 的 settings.json 充当全局成功条件。
product_status_for_user() {
  user_home="$1"
  claude_state='未安装或未写入'
  if grep -q 'AXIVOW_MANAGED_HOOK=1' "$user_home/.claude/settings.json" 2>/dev/null; then
    claude_state='已写入 Hook'
  fi
  dsh_state='未启用或未安装'
  # 每个 (home, profile) 一份状态文件；只有 mode=bundle 才是真正注册完成。
  for state_file in "$user_home"/.axivow/deepseek-harness-*.json; do
    [ -f "$state_file" ] || continue
    if grep -q '"mode"[[:space:]]*:[[:space:]]*"bundle"' "$state_file" 2>/dev/null; then
      dsh_state='已注册 bundle'
    else
      dsh_state='已写入但未完成注册'
    fi
    break
  done
  say "  - Claude Code：$claude_state"
  say "  - DeepSeek Harness：$dsh_state"
}

install_hook_for_user() {
  # 插件以普通用户运行，必须读取该用户自己的 bridge 状态副本（0600），
  # 不能读取机器级共享目录中的 root-only state。
  user_home=$(resolve_user_home "$target_user")
  user_mods_state="$user_home/.axivow/mods-bridge.json"
  install_rc=0
  # Go flag 的帮助输出使用单横线（-mods-state）；这里同时接受单/双横线。
  if "$INSTALL_DIR/axivow-agent" install --help 2>&1 | grep -q -e 'mods-state'; then
    # sudo -u 在部分环境会保留调用者的 HOME（root 可能是 /）。显式交给目标用户，
    # 避免 axivow-agent install 把 Hook 写到 /.claude。
    sudo -u "$target_user" env HOME="$user_home" USER="$target_user" LOGNAME="$target_user" "$INSTALL_DIR/axivow-agent" install --config "$user_cfg" --mods-state "$user_mods_state" || install_rc=$?
  else
    say "当前 CLI 未提供 --mods-state，使用默认的用户状态路径安装。"
    sudo -u "$target_user" env HOME="$user_home" USER="$target_user" LOGNAME="$target_user" "$INSTALL_DIR/axivow-agent" install --config "$user_cfg" || install_rc=$?
  fi
  # 未安装的可选产品会让 install 返回非 0（逐产品错误已打印）。这不是设备
  # 注册失败，也不是其他产品失败；逐产品结论由 product_status_for_user 给出。
  product_status_for_user "$user_home"
  return 0
}

# 解析 DeepSeek Harness profile：优先 desktop（桌面版实际使用），否则第一个
# 已初始化的 profile。找不到返回空，表示维持未启用。
detect_dsh_profile() {
  profiles_root="$1/.dsh/profiles"
  [ -d "$profiles_root" ] || return 0
  if [ -f "$profiles_root/desktop/package.json" ]; then
    printf '%%s' desktop
    return 0
  fi
  for candidate in "$profiles_root"/*; do
    [ -d "$candidate" ] || continue
    if [ -f "$candidate/package.json" ]; then
      basename "$candidate"
      return 0
    fi
  done
}

install_helper_for_user() {
  uid="$(id -u "$target_user" 2>/dev/null || true)"
  case "$os" in
    darwin)
      agents="$user_home/Library/LaunchAgents"
      plist="$agents/com.axivow.agent.helper.plist"
      mkdir -p "$agents"
      # The installer runs as root; hand the directory back to the user so they
      # can manage their own LaunchAgents.
      chown "$target_user" "$agents"
      cat > "$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.axivow.agent.helper</string>
  <key>ProgramArguments</key><array>
    <string>$INSTALL_DIR/axivow-agent</string><string>helper</string>
    <string>--config</string><string>$user_cfg</string>
    <string>--ensure-integration</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>$user_dir/helper.log</string>
  <key>StandardErrorPath</key><string>$user_dir/helper.log</string>
</dict></plist>
PLIST
      chown "$target_user" "$plist"
      chmod 0644 "$plist"
      sudo -u "$target_user" launchctl bootout "gui/$uid/com.axivow.agent.helper" 2>/dev/null || true
      sudo -u "$target_user" launchctl bootstrap "gui/$uid" "$plist" 2>/dev/null || \
        say "警告：LaunchAgent 注册失败；该用户登录后可在图形会话执行 launchctl bootstrap gui/$uid $plist"
      ;;
    linux)
      unit_dir="$user_home/.config/systemd/user"
      unit="$unit_dir/axivow-agent-helper.service"
      mkdir -p "$unit_dir"
      cat > "$unit" <<UNIT
[Unit]
Description=Axivow per-user helper
After=default.target

[Service]
ExecStart="$INSTALL_DIR/axivow-agent" helper --config "$user_cfg" --ensure-integration
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
UNIT
      chown -R "$target_user" "$unit_dir"
      sudo -u "$target_user" env XDG_RUNTIME_DIR="/run/user/$uid" systemctl --user daemon-reload 2>/dev/null || true
      sudo -u "$target_user" env XDG_RUNTIME_DIR="/run/user/$uid" systemctl --user enable --now axivow-agent-helper.service 2>/dev/null || \
        say "警告：用户级 systemd 注册失败；该用户登录后可执行 systemctl --user enable --now axivow-agent-helper.service"
      ;;
  esac
}

say "==> 为用户级 AI Agent 集成做准备（逐产品结果独立）"
target_user="${SUDO_USER:-}"
if [ -z "$target_user" ]; then
  say "未检测到 SUDO_USER，无法确定发起安装的真实用户。"
  say "请以 sudo 运行本脚本，或手动为目标用户执行："
  say "  $INSTALL_DIR/axivow-agent install --config ~/.axivow/agent.yaml"
  say "（不会为 root 安装 Hook；根配置仅供机器级服务使用。）"
elif [ "$target_user" = "root" ]; then
  say "SUDO_USER 为 root，跳过用户级 Hook（不把 Hook 安装到 root 名下）。"
  say "请以 sudo 由目标用户运行本脚本，或手动为目标用户执行 install。"
else
  user_home="$(resolve_user_home "$target_user")"
  if [ -z "$user_home" ] || [ ! -d "$user_home" ]; then
    die "无法解析用户 $target_user 的 home 目录（不使用 sudo 下的 HOME 环境变量）"
  fi
  user_dir="$user_home/.axivow"
  user_cfg="$user_dir/agent.yaml"
  user_spool="$user_dir/events.jsonl"
  mkdir -p "$user_dir"
  dsh_profile="$(detect_dsh_profile "$user_home")"
  dsh_enabled=false
  if [ -n "$dsh_profile" ] && grep -q 'deepseek_harness' "$user_cfg" 2>/dev/null; then
    if grep -Eq 'enabled[[:space:]]*:[[:space:]]*true' "$user_cfg"; then
      dsh_enabled=true
    fi
  fi
  # 受控安装配置优先：非交互场景必须显式提供完整用户 YAML，不能用环境变量
  # 或管道 stdin 偷偷开启集成。
  if [ -n "$PRODUCT_CONFIG" ]; then
    [ -r "$PRODUCT_CONFIG" ] || die "安装配置不可读：$PRODUCT_CONFIG"
    cp "$PRODUCT_CONFIG" "$user_cfg"
    if grep -q 'deepseek_harness' "$user_cfg" && grep -Eq 'enabled[[:space:]]*:[[:space:]]*true' "$user_cfg"; then
      dsh_enabled=true
    fi
  elif [ -f "$user_cfg" ]; then
    # 重装/升级保留用户既有集成配置，绝不覆盖。
    say "==> 保留既有用户配置 $user_cfg"
  else
    dsh_enabled=false
    if [ -n "$dsh_profile" ]; then
      if ( : < /dev/tty ) 2>/dev/null; then
        printf '\n检测到 DeepSeek Harness profile「%%s」。是否为本用户接入 Axivow（显式 opt-in，默认否）？[y/N] ' "$dsh_profile" > /dev/tty
        answer=''
        read -r answer < /dev/tty || answer=''
        case "$answer" in
          y|Y|yes|YES) dsh_enabled=true ;;
        esac
      else
        say "非交互安装：DeepSeek Harness 保持未启用。需要时提供受控安装配置作为第一个参数。"
      fi
    fi
    cat > "$user_cfg" <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR" # Hook 不建立 gRPC 连接，只读共享策略缓存
$allow_plaintext
$grpc_tls_block
state:
  identity_dir: "$user_dir/identity"
  policy_cache_file: "$policy_cache"
  event_spool_file: "$user_spool"
YAML
    if [ "$dsh_enabled" = true ]; then
      cat >> "$user_cfg" <<YAML
integrations:
  deepseek_harness:
    enabled: true
    profile: "$dsh_profile"
YAML
      say "==> 已写入 DeepSeek Harness 接入（profile=$dsh_profile）；HOME/CLI 由 Agent 按真实用户解析"
    fi
  fi
  if [ ! -e "$user_spool" ]; then : > "$user_spool"; fi
  chmod 0700 "$user_dir"
  chmod 0600 "$user_cfg" "$user_spool"
  chown -R "$target_user" "$user_dir"
  if command -v sudo >/dev/null 2>&1; then
    install_hook_for_user || say "警告：为用户 $target_user 安装产品集成失败，请手动执行 install"
    install_helper_for_user || say "警告：为用户 $target_user 注册登录 Helper 失败，请手动启动 helper"
  else
    say "警告：未找到 sudo，无法以 $target_user 身份安装 Hook。"
    say "请该用户手动执行：$INSTALL_DIR/axivow-agent install --config ~/.axivow/agent.yaml"
  fi
fi

if [ "$os" = darwin ]; then
  fda_state=unknown
  i=0
  while [ $i -lt 12 ]; do
    new_log=$(tail -n +$((log_before + 1)) "$agent_log" 2>/dev/null || true)
    if printf '%%s' "$new_log" | grep -q 'full_disk_access_denied'; then fda_state=denied; break; fi
    if printf '%%s' "$new_log" | grep -q 'full_disk_access_granted'; then fda_state=granted; break; fi
    sleep 1
    i=$((i + 1))
  done
  if [ "$fda_state" = denied ]; then
    say ""
    say "⚠️ macOS 未授予 Axivow Agent 完全磁盘访问权限。"
    say "   受影响：Desktop、Documents、Downloads 下的项目 CLAUDE.md / Skill / MCP 无法读取，会显示为部分扫描与当前缺口。"
    say "   修复：系统设置 → 隐私与安全性 → 完全磁盘访问权限 → + → 选择 $INSTALL_DIR/axivow-agent，然后重启服务。"
    if [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ]; then
      sudo -u "$SUDO_USER" open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null || true
    else
      open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null || true
    fi
  fi
fi

if [ "$service_ok" -ne 1 ]; then
  say ""
  say "安装未完成：Axivow Agent 服务未注册或未处于 active 状态（退出码 1）。"
  exit 1
fi

say ""
say "安装完成。"
say "  - 服务状态：$( [ "$os" = darwin ] && echo 'launchctl print system/com.axivow.agent' || echo 'systemctl status axivow-agent' )"
say "  - 策略缓存由机器级服务写入：${policy_cache}（0644）；用户 Hook 只读取这份共享缓存。"
say "  - 事件由各用户 Hook 写入 \$HOME/.axivow/events.jsonl（0600），服务按 $spool_glob 汇总。"
say "  - 设备信息：控制台「资产与端点 → 端点」应出现本机，状态为 online"
say "  - 可选产品（Claude Code / DeepSeek Harness 等）由 integrations.<product>.enabled 显式开启；未开启时只做只读发现。"
say "  - DeepSeek Harness 需要先由 dsh 初始化 profile，再设置 integrations.deepseek_harness.enabled=true 与 profile。"
say "  - 其他用户登录后需各自执行：$INSTALL_DIR/axivow-agent install --config ~/.axivow/agent.yaml"
say "  - 卸载：sudo $INSTALL_DIR/axivow-agent purge --config /etc/axivow/agent.yaml；各用户另需执行 uninstall --config ~/.axivow/agent.yaml"
say "注意：当前制品仅做 SHA-256 校验，生产环境需补充发布签名验证。"
say "注意：系统权限、Hook 生效与阻断效果需按 docs/operations/agent-manual-test.md 人工验证。"
`
