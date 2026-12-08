#!/usr/bin/env bash
# Sandbox 节点前置检查。默认 runc；需要 Kata 时显式 --profile kata 或 all。
set -euo pipefail

profile=runc
while [[ $# -gt 0 ]]; do
  case "$1" in
    --profile) profile="${2:?--profile 需要 runc|kata|all}"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
case "$profile" in runc|kata|all) ;; *) echo "invalid profile: $profile" >&2; exit 2 ;; esac

fail=0
add() { printf '%-32s %s\n' "$1" "$2"; }
need_runc=1
need_kata=0
[[ "$profile" == "kata" ]] && { need_runc=0; need_kata=1; }
[[ "$profile" == "all" ]] && need_kata=1

add profile "$profile"
if ! command -v docker >/dev/null 2>&1; then
  add docker "missing"; fail=1
else
  add docker "$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo unreadable)"
fi

runtimes=$(docker info --format '{{json .Runtimes}}' 2>/dev/null || true)
if [[ -z "$runtimes" ]]; then
  add runtimes "unreadable"; fail=1
else
  add runtimes "$runtimes"
fi
if [[ "$need_runc" == 1 ]] && ! grep -q '"runc"' <<<"$runtimes"; then
  add runc "not registered"; fail=1
fi
if [[ "$need_kata" == 1 ]]; then
  if ! grep -q '"kata"' <<<"$runtimes"; then
    add kata "not registered"; fail=1
  fi
  if [[ ! -e /dev/kvm ]]; then
    add /dev/kvm "missing"; fail=1
  else
    add /dev/kvm "present"
  fi
  if ! command -v kata-runtime >/dev/null 2>&1; then
    add kata-runtime "missing"; fail=1
  else
    add kata-runtime "$(kata-runtime --version 2>/dev/null | head -1 || echo unreadable)"
  fi
fi

kb=$(df -Pk /var/lib | awk 'NR==2 {print $4}')
add disk_free_kb "$kb"
[[ "$kb" -ge 20971520 ]] || { add disk "需要至少 20 GiB"; fail=1; }

for tool in nft nsenter; do
  if command -v "$tool" >/dev/null 2>&1; then
    add "$tool" "$(command -v "$tool")"
  else
    add "$tool" "missing（出站策略需要）"; fail=1
  fi
done

if [[ -f /sys/fs/cgroup/cgroup.controllers ]]; then
  add cgroup "v2"
else
  add cgroup "v1（建议启用 cgroup v2）"
fi

if [[ "$fail" != 0 ]]; then
  echo "preflight failed" >&2
  exit 1
fi
echo "preflight ok"
