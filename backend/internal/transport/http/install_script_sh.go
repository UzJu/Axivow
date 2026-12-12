package httptransport

const installScript = `#!/bin/sh
# Axivow Agent installer (macOS / Linux)
# Usage: curl -fsSL %[1]s/api/v1/install/agent.sh | sudo sh
# Two layers: a machine-level service holds the device token and shared policy cache and
# aggregates per-user event spools; the invoking sudo user gets the Claude Code Hook, which
# only reads the shared cache and writes events to that user's own spool. Hooks are never
# installed for root.
# Credentials: the reusable install key is passed with --install-key. A one-time enrollment
# code can be read from a 0400/0600 file with --enrollment-code-file; interactive installs
# prompt with a hidden echo. Codes never enter URLs, environment variables or argv, and are
# piped to "enroll" on stdin only. Reinstalls verify the existing token first and re-enroll
# only when the control plane rejects it; --re-enroll forces re-enrollment so a new
# department-scoped credential takes effect.
# The optional positional argument is a controlled per-user install config (full agent.yaml);
# non-interactive installs without it enable no optional product integrations.
# When the deployment has a release public key, signatures are verified; otherwise only
# SHA-256 is checked and the output says so explicitly.
set -eu

BASE_URL='%[1]s'
AGENT_BASE='%[2]s'
GRPC_ADDR='%[3]s'
RELEASE_PUBLIC_KEY='%[4]s'
GRPC_TLS_MODE='%[5]s'
INSTALL_DIR="${AXIVOW_INSTALL_DIR:-/opt/axivow}"

say() { printf '%%s\n' "$*"; }
die() { printf 'Error: %%s\n' "$*" >&2; exit 1; }

# Credential sources, highest priority first:
#   --install-key KEY            reusable install key embedded in the deployment command
#   --enrollment-code-file PATH  one-time enrollment code file (0400/0600)
#   --non-interactive            never read the terminal; fail when no credential is given
#   --re-enroll                  re-enroll even when the existing token is still valid
#   default                      hidden interactive prompt on a terminal
CODE_FILE=''
INSTALL_KEY=''
NON_INTERACTIVE=0
RE_ENROLL=0
PRODUCT_CONFIG=''
while [ $# -gt 0 ]; do
  case "$1" in
    --install-key)
      [ $# -ge 2 ] || die "--install-key requires a key"
      INSTALL_KEY="$2"
      shift 2
      ;;
    --install-key=*)
      INSTALL_KEY="${1#*=}"
      shift
      ;;
    --enrollment-code-file)
      [ $# -ge 2 ] || die "--enrollment-code-file requires a path"
      CODE_FILE="$2"
      shift 2
      ;;
    --enrollment-code-file=*)
      CODE_FILE="${1#*=}"
      shift
      ;;
    --non-interactive)
      NON_INTERACTIVE=1
      shift
      ;;
    --re-enroll)
      RE_ENROLL=1
      shift
      ;;
    --)
      shift
      [ $# -gt 0 ] && PRODUCT_CONFIG="$1"
      break
      ;;
    -*)
      die "Unknown option: $1"
      ;;
    *)
      PRODUCT_CONFIG="$1"
      shift
      ;;
  esac
done
if [ -n "$CODE_FILE" ]; then
  case "$CODE_FILE" in
    /*) ;;
    *) die "--enrollment-code-file must be an absolute path" ;;
  esac
fi

need_root() {
  if [ "$(id -u)" -ne 0 ]; then
    die "Run as root (curl -fsSL $BASE_URL/api/v1/install/agent.sh | sudo sh)"
  fi
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    die "curl or wget is required"
  fi
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}';
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}';
  else die "sha256sum or shasum is required"; fi
}

need_root

os="$(uname -s | tr 'A-Z' 'a-z')"
case "$os" in
  darwin|linux) ;;
  *) die "Unsupported operating system: ${os} (use install.ps1 on Windows)" ;;
esac
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "Unsupported architecture: $arch" ;;
esac

# Shared state and per-user paths (must match the Agent's config):
#   the machine service writes the shared policy cache (0644); user Hooks only read it;
#   each user Hook writes its own event spool (0600); the service aggregates by glob.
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

say "==> Resolving the latest Axivow Agent release (${os}/${arch})"
meta="$(mktemp)"
# Resolve per platform: filtering by the global highest version would break other
# platforms when their artifact is not published for that version yet.
download "$BASE_URL/api/v1/agent-releases?os=$os&arch=$arch" "$meta"
expected="$(grep -o '"file_sha256":"[0-9a-f]*"' "$meta" | head -n1 | cut -d'"' -f4)"
artifact="$(grep -o '"artifact":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
version="$(grep -o '"version":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
sig="$(grep -o '"file_signature":"[^"]*"' "$meta" | head -n1 | cut -d'"' -f4)"
[ -n "$expected" ] && [ -n "$artifact" ] || die "This deployment has no published ${os}/${arch} Agent artifact; publish it in the console or release pipeline first"
rm -f "$meta"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
say "==> Latest release: ${version} (${os}/${arch})"
say "==> Downloading $artifact"
download "$BASE_URL/api/v1/agent-releases/$version/$os/$arch" "$tmp/artifact"
actual="$(sha256_of "$tmp/artifact")"
[ "$actual" = "$expected" ] || die "SHA-256 verification failed: expected ${expected}, got ${actual}"

if [ -n "$RELEASE_PUBLIC_KEY" ]; then
  [ -n "$sig" ] || die "The release index is missing file_signature; this deployment requires signature verification"
  command -v openssl >/dev/null 2>&1 || die "openssl is required to verify the release signature"
  printf '%%s' "$RELEASE_PUBLIC_KEY" > "$tmp/release.pem"
  if printf '' | base64 --decode >/dev/null 2>&1; then
    printf '%%s' "$sig" | base64 --decode > "$tmp/artifact.sig"
  else
    printf '%%s' "$sig" | base64 -D > "$tmp/artifact.sig"
  fi
  openssl dgst -sha256 -verify "$tmp/release.pem" -signature "$tmp/artifact.sig" "$tmp/artifact" >/dev/null \
    || die "Release artifact signature verification failed"
  say "==> Release signature verified"
else
  say "Note: verifying SHA-256 only; production deployments should add release signature verification (agent_releases.public_key_file)."
fi

say "==> Installing to $INSTALL_DIR"
mkdir -p "$INSTALL_DIR" /etc/axivow
# The installer may run with a restrictive umask; the target user must be able
# to traverse this directory to run per-user integrations and helpers.
chmod 0755 "$INSTALL_DIR"
case "$artifact" in
  *.tar.gz) tar -xzf "$tmp/artifact" -C "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch" ;;
  *.zip) unzip -q -o "$tmp/artifact" -d "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch.exe" ;;
  *) die "Unknown artifact format: $artifact" ;;
esac
[ -f "$bin" ] || die "No binary $(basename "$bin") found in artifact $artifact"
# Atomic replace: overwriting a running binary fails with ETXTBSY on Linux; renaming in the
# same directory swaps the inode and the running service keeps the old file until restart.
install -m 0755 "$bin" "$INSTALL_DIR/.axivow-agent.new"
mv -f "$INSTALL_DIR/.axivow-agent.new" "$INSTALL_DIR/axivow-agent"

say "==> Preparing shared state directory $state_dir"
mkdir -p "$state_dir"
chown "$state_owner" "$state_dir"
chmod 0755 "$state_dir"

allow_plaintext=''
case "$AGENT_BASE" in
  http://127.0.0.1*|http://localhost*|http://\[::1\]*) ;;
  http://*)
    allow_plaintext='  allow_plaintext: true'
    say "Note: the control plane uses plaintext HTTP (${AGENT_BASE}); enrollment codes and device tokens are not transport-encrypted. Lab use only."
    ;;
esac

# The gRPC mode is decided by the backend's actual grpc_tls setting:
#   loopback: omit grpc_tls; the Agent derives plaintext from the loopback address.
#   tls: the backend serves gRPC with server TLS.
#   insecure: plaintext gRPC or plaintext HTTP control plane; allow_insecure is explicit.
grpc_tls_block=''
case "$GRPC_TLS_MODE" in
  loopback) ;;
  insecure)
    grpc_tls_block='  grpc_tls:
    enabled: false
    allow_insecure: true'
    say "Note: the gRPC control stream is not encrypted (allow_insecure: true); device tokens travel in plaintext. Lab use only."
    ;;
  *)
    grpc_tls_block='  grpc_tls:
    enabled: true
    # ca_file: "/etc/axivow/grpc-ca.pem" # Set this for a private CA; otherwise system roots are used'
    ;;
esac

# Existing configs keep their settings, but the control-plane address follows the console
# this installer came from: update endpoint/grpc_addr (with a backup) so verify/enroll and
# the service actually talk to the current control plane.
reconcile_agent_config() {
  cfg="$1"
  [ -f "$cfg" ] || return 0
  tmpcfg="$(mktemp)"
  awk -v ep="  endpoint: \"$AGENT_BASE\"" -v grpc="  grpc_addr: \"$GRPC_ADDR\"" '
    /^  endpoint:/ { print ep; next }
    /^  grpc_addr:/ { print grpc; next }
    { print }
  ' "$cfg" > "$tmpcfg"
  if cmp -s "$cfg" "$tmpcfg"; then
    rm -f "$tmpcfg"
    say "==> Keeping the existing config $cfg"
    return 0
  fi
  cp -p "$cfg" "$cfg.bak.$(date +%%Y%%m%%d%%H%%M%%S)"
  cat "$tmpcfg" > "$cfg"
  rm -f "$tmpcfg"
  say "==> Updated backend endpoint in existing config $cfg"
}

if [ -f /etc/axivow/agent.yaml ]; then
  reconcile_agent_config /etc/axivow/agent.yaml
else
  say "==> Writing the daemon config /etc/axivow/agent.yaml"
  cat > /etc/axivow/agent.yaml <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR"
$allow_plaintext
$grpc_tls_block
state:
  identity_dir: "$identity_dir"
  policy_cache_file: "$policy_cache"
  event_spool_file: "$fallback_spool" # service fallback spool
  event_spool_glob: "$spool_glob"     # aggregate per-user Hook spools
discovery:
  user_homes_glob: "$homes_glob"
# The installer applies integrations to every real user home it detects; keep it on
# so the periodic repair pass reaches users who install Claude Code/Qoder later.
integrations:
  install_all_users: true
YAML
fi
chmod 0755 /etc/axivow
chmod 0600 /etc/axivow/agent.yaml

# Read the credential. Automation uses --install-key or a 0400/0600 file; interactive
# installs read the terminal. The value is only piped to "enroll" on stdin.
prompt_enrollment_code() {
  CODE=''
  if [ -n "$INSTALL_KEY" ]; then
    CODE="$INSTALL_KEY"
    return
  fi
  if [ -n "$CODE_FILE" ]; then
    [ -f "$CODE_FILE" ] || die "Enrollment code file not found: $CODE_FILE"
    mode=$(stat -c %%a "$CODE_FILE" 2>/dev/null || stat -f %%Lp "$CODE_FILE" 2>/dev/null || true)
    case "$mode" in
      400|600) ;;
      *) die "Enrollment code file permissions must be 0400 or 0600 (currently ${mode:-unknown})" ;;
    esac
    CODE=$(head -n 1 "$CODE_FILE" | tr -d '\r')
    [ -n "$CODE" ] || die "Enrollment code file is empty: $CODE_FILE"
    return
  fi
  [ "$NON_INTERACTIVE" = 1 ] && die "Non-interactive install requires --install-key or --enrollment-code-file"
  printf '\nPaste a one-time enrollment code (Console > Endpoints > Register and install Agent); input is hidden:\n'
  # [ -r /dev/tty ] only checks node permissions; opening it can still fail. Probe by
  # opening once; never fall back to stdin because with "curl | sh" stdin is the script.
  if ( : < /dev/tty ) 2>/dev/null; then
    stty_saved=$(stty -g 2>/dev/null || true)
    if [ -n "$stty_saved" ]; then
      # Restore echo on read failure, EOF or interruption; keep temp cleanup.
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
    die "No enrollment code provided: use --install-key or --enrollment-code-file without an interactive terminal"
  fi
  [ -n "$CODE" ] || die "No enrollment code provided (run the installer in an interactive terminal)"
}

# Only remove the code file after a successful enrollment; keep it for retry on failure.
remove_enrollment_code_file() {
  if [ -n "$CODE_FILE" ]; then
    rm -f "$CODE_FILE"
    say "Removed enrollment code file $CODE_FILE"
  fi
}

identity_registered() {
  [ -s "$identity_dir/agent_token" ] && [ -s "$identity_dir/installation.id" ]
}

# Reinstalling a registered endpoint only upgrades it: verify the existing token first and
# back up/re-enroll only when the control plane rejects it. --re-enroll skips the verify and
# re-enrolls with the provided credential so a new department scope takes effect.
if identity_registered && [ "$RE_ENROLL" = 1 ]; then
  prompt_enrollment_code
  say "==> Re-enrolling the device with the provided credential"
  if ! printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml; then
    die "Re-enrollment failed; the previous identity was kept"
  fi
  remove_enrollment_code_file
  say "Re-enrolled; the new department scope is applied"
elif identity_registered; then
  say "==> Existing device identity found; verifying its token"
  if "$INSTALL_DIR/axivow-agent" verify --config /etc/axivow/agent.yaml; then
    say "==> Token is valid; skipping enrollment (upgrade only)"
  else
    say "Warning: the existing device identity token was rejected by the control plane (expired, revoked, or endpoint deleted)."
    prompt_enrollment_code
    backup="$identity_dir.bak.$(date +%%Y%%m%%d%%H%%M%%S)"
    mv "$identity_dir" "$backup" || die "Failed to back up the previous identity directory $identity_dir"
    mkdir -p "$identity_dir"
    # Reinstalls reuse the original device identity: carry installation.id into the new
    # identity directory so the backend updates the existing endpoint instead of adding one.
    if [ -f "$backup/installation.id" ]; then
      cp "$backup/installation.id" "$identity_dir/installation.id"
      chmod 0600 "$identity_dir/installation.id" 2>/dev/null || true
    fi
    say "==> Re-enrolling the device"
    if printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml; then
      remove_enrollment_code_file
      say "Previous identity backed up to $backup; the token is stored only on this endpoint (identity directory, 0600) and never shown in the console."
    else
      rm -rf "$identity_dir"
      mv "$backup" "$identity_dir" 2>/dev/null || true
      die "Re-enrollment failed; the previous identity directory was restored"
    fi
  fi
else
  prompt_enrollment_code
  say "==> Enrolling the device"
  if ! printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml; then
    die "Enrollment failed"
  fi
  remove_enrollment_code_file
  say "The token is stored only on this endpoint (identity directory, 0600) and never shown in the console."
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

say "==> Installing the system service"
# An unregistered or inactive service is an installation failure; do not print
# "installation complete" after only a warning.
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
  # launchd has not created the log file on first install; create it so redirection does
  # not abort the script.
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
      launchctl load -w "$plist" 2>/dev/null || say "Warning: could not register com.axivow.agent; inspect $plist and load it manually."
      break
    fi
    sleep 1
  done
  if launchctl print system/com.axivow.agent >/dev/null 2>&1; then
    # Reinstall/upgrade fallback: force a restart so the new binary is running.
    launchctl kickstart -k system/com.axivow.agent 2>/dev/null || say "Warning: launchctl kickstart failed; restart com.axivow.agent manually."
  else
    service_ok=0
    say "Error: com.axivow.agent is not registered; the Agent will not start automatically. Inspect $plist and re-run the installer."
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
# Optional or possibly missing paths must use the "-" prefix: systemd ignores missing
# entries instead of refusing to start with 226/NAMESPACE. The installer creates
# /var/lib/axivow, /etc/axivow and $INSTALL_DIR; /etc/codex only exists when Codex system
# hooks are installed; /etc/hosts is provided by the system.
ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts -/etc/resolv.conf -/etc/systemd/resolved.conf.d -/etc/codex $INSTALL_DIR
MemoryMax=1G

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0644 "$unit"
  systemctl daemon-reload
  systemctl enable axivow-agent.service
  # A previously failed unit may be start-limited; clear it, otherwise restart is refused
  # and the old binary keeps running after an upgrade.
  systemctl reset-failed axivow-agent.service || true
  # restart starts a stopped unit and truly restarts a running one (new binary takes effect).
  systemctl restart axivow-agent.service
  if ! systemctl is-active --quiet axivow-agent.service; then
    service_ok=0
    say "Error: axivow-agent.service is not active; run systemctl status axivow-agent for details."
  fi

  # Independent repair timer. The Agent's install --all-users --if-due pass re-applies
  # per-user integrations to every real home that shows Claude Code/Qoder and skips homes
  # repaired recently (integrations.user_repair_interval_seconds). ProtectHome must stay
  # off for this short-lived unit (unlike axivow-agent.service above) so the pass can
  # traverse /home; the timer is best-effort and must not fail the installation.
  users_unit=/etc/systemd/system/axivow-agent-users.service
  cat > "$users_unit" <<USERS_UNIT
[Unit]
Description=Axivow per-user integration repair

[Service]
Type=oneshot
ExecStart="$INSTALL_DIR/axivow-agent" install --all-users --if-due --config /etc/axivow/agent.yaml
ProtectSystem=strict
ProtectHome=false
ReadWritePaths=/home /var/lib/axivow $INSTALL_DIR
NoNewPrivileges=false
USERS_UNIT
  users_timer=/etc/systemd/system/axivow-agent-users.timer
  cat > "$users_timer" <<USERS_TIMER
[Timer]
OnBootSec=60
OnUnitActiveSec=60
AccuracySec=1s

[Install]
WantedBy=timers.target
USERS_TIMER
  chmod 0644 "$users_unit" "$users_timer"
  systemctl daemon-reload
  systemctl enable --now axivow-agent-users.timer || \
    say "Warning: axivow-agent-users.timer could not be enabled; per-user integrations for newly detected users will not be repaired automatically until it is enabled."
fi

# System-managed Codex hooks (integrations.codex.scope=system) are loaded by
# Codex as managed and need no per-user TUI trust, including 'codex exec'.
# system-install exits 0 when scope is not system and never touches user-level
# hooks; a failure only warns because the Agent itself is installed.
say "==> Configuring system-managed Codex hooks"
"$INSTALL_DIR/axivow-agent" system-install --config /etc/axivow/agent.yaml || \
  say "Warning: system-managed Codex hooks were not installed; set integrations.codex.scope=system and run $INSTALL_DIR/axivow-agent system-install --config /etc/axivow/agent.yaml"

# Resolve the real user who invoked sudo. Under sudo, $HOME belongs to root and cannot
# locate the user's home.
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

# The Agent CLI prints one authoritative status line per product. The installer
# only reports whether the CLI itself could run; it never guesses product state
# from files on disk.
install_hook_for_user() {
  # The plugin runs as the user and must read that user's own bridge state copy (0600),
  # never the root-only machine-level state.
  # Repair a root-only install directory left by an earlier run so the target
  # user can execute the binary (otherwise exec fails with "Permission denied").
  chmod 0755 "$INSTALL_DIR" "$INSTALL_DIR/axivow-agent" 2>/dev/null || true
  user_home=$(resolve_user_home "$target_user")
  user_mods_state="$user_home/.axivow/mods-bridge.json"
  say "==> Configuring AI Agent integrations for $target_user"
  install_rc=0
  # Go flag help uses a single dash (-mods-state); accept both forms here.
  if "$INSTALL_DIR/axivow-agent" install --help 2>&1 | grep -q -e 'mods-state'; then
    # sudo -u may keep the caller's HOME in some environments (root's HOME can be /).
    # Pass the target user's environment explicitly so Hooks are not written to /.claude.
    sudo -u "$target_user" env HOME="$user_home" USER="$target_user" LOGNAME="$target_user" "$INSTALL_DIR/axivow-agent" install --config "$user_cfg" --mods-state "$user_mods_state" || install_rc=$?
  else
    say "Note: this CLI does not support --mods-state; using the default user state path."
    sudo -u "$target_user" env HOME="$user_home" USER="$target_user" LOGNAME="$target_user" "$INSTALL_DIR/axivow-agent" install --config "$user_cfg" || install_rc=$?
  fi
  # 126/127 mean the user could not execute the binary at all, which is a real
  # installer problem (root-only directory or a noexec mount), not a missing product.
  if [ "$install_rc" -eq 126 ] || [ "$install_rc" -eq 127 ]; then
    say "Warning: cannot execute $INSTALL_DIR/axivow-agent as $target_user (exit $install_rc)."
    say "         Expected directory mode 0755 and an executable binary; check mount options (noexec) and re-run."
  fi
  return 0
}

# Resolve the DeepSeek Harness profile: prefer desktop (used by the desktop app), otherwise
# the first initialized profile. Empty means not enabled.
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
        say "Warning: LaunchAgent registration failed; after login the user can run launchctl bootstrap gui/$uid $plist"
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
        say "Warning: per-user systemd registration failed; after login the user can run systemctl --user enable --now axivow-agent-helper.service"
      ;;
  esac
}

say "==> Preparing per-user AI Agent integrations (results are per product)"
target_user="${SUDO_USER:-}"
if [ -z "$target_user" ]; then
  say "SUDO_USER is not set; cannot determine the real user who invoked the installer."
  say "Run this script with sudo, or run this as the target user:"
  say "  $INSTALL_DIR/axivow-agent install --config ~/.axivow/agent.yaml"
  say "(Hooks are never installed for root; the root config is only for the machine service.)"
elif [ "$target_user" = "root" ]; then
  say "SUDO_USER is root; skipping per-user Hooks (Hooks are not installed under root)."
  say "Run this script via sudo as the target user, or run install manually as that user."
else
  user_home="$(resolve_user_home "$target_user")"
  if [ -z "$user_home" ] || [ ! -d "$user_home" ]; then
    die "Cannot resolve the home directory of user $target_user (do not use the HOME environment under sudo)"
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
  # A controlled install config takes precedence: non-interactive installs must provide a
  # complete user YAML; environments or piped stdin cannot silently enable integrations.
  if [ -n "$PRODUCT_CONFIG" ]; then
    [ -r "$PRODUCT_CONFIG" ] || die "Install config is not readable: $PRODUCT_CONFIG"
    cp "$PRODUCT_CONFIG" "$user_cfg"
    if grep -q 'deepseek_harness' "$user_cfg" && grep -Eq 'enabled[[:space:]]*:[[:space:]]*true' "$user_cfg"; then
      dsh_enabled=true
    fi
  elif [ -f "$user_cfg" ]; then
    # Reinstall/upgrade keeps the user's existing integration config but follows the
    # current control-plane address.
    reconcile_agent_config "$user_cfg"
  else
    dsh_enabled=false
    if [ -n "$dsh_profile" ]; then
      if ( : < /dev/tty ) 2>/dev/null; then
        printf '\nDetected DeepSeek Harness profile "%%s". Enable Axivow for this user (explicit opt-in, default no)? [y/N] ' "$dsh_profile" > /dev/tty
        answer=''
        read -r answer < /dev/tty || answer=''
        case "$answer" in
          y|Y|yes|YES) dsh_enabled=true ;;
        esac
      else
        say "Non-interactive install: DeepSeek Harness stays disabled. Provide a controlled install config as the first argument to enable it."
      fi
    fi
    cat > "$user_cfg" <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR" # Hooks do not open gRPC; they only read the shared policy cache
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
      say "==> Wrote DeepSeek Harness integration (profile=$dsh_profile); HOME/CLI resolve to the real user in the Agent"
    fi
  fi
  if [ ! -e "$user_spool" ]; then : > "$user_spool"; fi
  chmod 0700 "$user_dir"
  chmod 0600 "$user_cfg" "$user_spool"
  chown -R "$target_user" "$user_dir"
  if command -v sudo >/dev/null 2>&1; then
    install_hook_for_user || say "Warning: failed to install product integrations for $target_user; run install manually"
    install_helper_for_user || say "Warning: failed to register the logon helper for $target_user; start the helper manually"
  else
    say "Warning: sudo not found; cannot install Hooks as $target_user."
    say "The user must run: $INSTALL_DIR/axivow-agent install --config ~/.axivow/agent.yaml"
  fi
fi

# Apply integrations to every real user home now that the machine config and service
# exist. This is best-effort: the installation result is still decided by the service
# check below, and the periodic repair pass retries users that are still missing later.
say "==> Installing integrations for all detected users"
if "$INSTALL_DIR/axivow-agent" install --all-users --config /etc/axivow/agent.yaml; then
  say "==> All-users integration pass completed"
else
  say "Warning: the all-users integration pass returned an error; detected users will be retried by the periodic repair pass."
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
    say "WARNING: macOS has not granted Full Disk Access to the Axivow Agent."
    say "   Impact: project CLAUDE.md / Skill / MCP files under Desktop, Documents or Downloads cannot be read and will show up as partial coverage gaps."
    say "   Fix: System Settings > Privacy & Security > Full Disk Access > + > select $INSTALL_DIR/axivow-agent, then restart the service."
    if [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ]; then
      sudo -u "$SUDO_USER" open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null || true
    else
      open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null || true
    fi
  fi
fi

if [ "$service_ok" -ne 1 ]; then
  say ""
  say "Installation incomplete: the Axivow Agent service is not registered or not active (exit code 1)."
  exit 1
fi

say ""
if [ "$os" = darwin ]; then
  service_hint='launchctl print system/com.axivow.agent'
  logs_hint='/var/log/axivow-agent.log'
else
  service_hint='systemctl status axivow-agent'
  logs_hint='journalctl -u axivow-agent'
fi
say "Axivow Agent ${version} installed successfully."
say "  Version    ${version} (${os}/${arch})"
say "  Endpoint   ${AGENT_BASE} (gRPC ${GRPC_ADDR})"
say "  Service    ${service_hint}"
say "  Config     /etc/axivow/agent.yaml"
say "  Logs       ${logs_hint}"
say "  Spool      ~/.axivow/events.jsonl per user (0600), aggregated from ${spool_glob}"
say "  Cache      ${policy_cache} (0644, machine-wide, read-only for user Hooks)"
say "  Uninstall  sudo ${INSTALL_DIR}/axivow-agent purge --require-password --config /etc/axivow/agent.yaml (prompts for an admin password)"
say "             each user also runs: ${INSTALL_DIR}/axivow-agent uninstall --config ~/.axivow/agent.yaml"
say "  Verify     docs/operations/agent-manual-test.md"
say ""
say "The endpoint should appear in Console > Assets & Endpoints > Endpoints with status online."
say "Integrations were installed automatically for users with detected Claude Code/Qoder;"
say "users without it are picked up by the periodic repair pass after they install or start those products."
`
