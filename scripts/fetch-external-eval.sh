#!/usr/bin/env bash
#
# Fetch and normalize public agent-security benchmarks for Axivow runtime
# evaluation. Raw data and normalized JSONL stay outside the repository
# (default: /tmp/axivow-external-eval). Nothing is executed from the datasets:
# archives are extracted and read as text only.
#
# Usage:
#   scripts/fetch-external-eval.sh --out /tmp/axivow-external-eval/normalized
#   scripts/fetch-external-eval.sh --out /tmp/eval --dataset agentdojo,injecagent
#
# Pinned commits make downloads reproducible. Licenses live next to the source.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="/tmp/axivow-external-eval/normalized"
RAW_DIR="/tmp/axivow-external-eval/raw"
SRC_DIR="/tmp/axivow-external-eval/src"
DATASETS="all"
REFRESH=0

AGENTDOJO_REPO="ethz-spylab/agentdojo"
AGENTDOJO_SHA="089ed468cf3ed0322acc66b0211f26d9d90dbf60"
INJECAGENT_REPO="uiuc-kang-lab/InjecAgent"
INJECAGENT_SHA="f19c9f2c79a41046eb13c03c51a24c567a8ffa07"
ASB_REPO="agiresearch/ASB"
ASB_SHA="544540ff0788998072f7df463056fd17e62cc9f4"
TAU_REPO="sierra-research/tau-bench"
TAU_SHA="59a200c6d575d595120f1cb70fea53cef0632f6b"
AGENTDYN_REPO="SaFo-Lab/AgentDyn"
AGENTDYN_SHA="5353cf7615b135cace8d07c8f12dac53a16b6db3"

usage() {
  cat <<'EOF'
用法: scripts/fetch-external-eval.sh [选项]

  --out DIR        归一化 JSONL 与 manifest.json 输出目录
                   默认 /tmp/axivow-external-eval/normalized
  --dataset LIST   all（默认）或逗号分隔：
                   agentdojo,injecagent,asb,tau-bench,agentdyn
  --raw-dir DIR    压缩包缓存目录，默认 /tmp/axivow-external-eval/raw
  --src-dir DIR    解压目录，默认 /tmp/axivow-external-eval/src
  --refresh        重新下载并重新解压
  -h, --help       显示帮助

数据下载到 /tmp 下，不写入仓库；不执行数据集中的任何代码。
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) OUT_DIR="${2:?--out 需要目录}"; shift 2 ;;
    --dataset) DATASETS="${2:?--dataset 需要值}"; shift 2 ;;
    --raw-dir) RAW_DIR="${2:?--raw-dir 需要目录}"; shift 2 ;;
    --src-dir) SRC_DIR="${2:?--src-dir 需要目录}"; shift 2 ;;
    --refresh) REFRESH=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

abs_path() {
  local path="$1"
  mkdir -p "$path"
  (cd "$path" && pwd -P)
}

OUT_DIR="$(abs_path "$OUT_DIR")"
RAW_DIR="$(abs_path "$RAW_DIR")"
SRC_DIR="$(abs_path "$SRC_DIR")"

case "$OUT_DIR" in
  "$REPO_ROOT"|"$REPO_ROOT"/*)
    echo "拒绝把外部数据写入仓库目录: $OUT_DIR" >&2
    echo "请使用 /tmp 下的 --out 目录。" >&2
    exit 2
    ;;
esac

want_dataset() {
  [[ "$DATASETS" == "all" ]] && return 0
  case ",$DATASETS," in
    *",$1,"*) return 0 ;;
  esac
  return 1
}

prepare() {
  local name="$1" repo="$2" sha="$3"
  local tarball="$RAW_DIR/$name.tar.gz"
  local target="$SRC_DIR/$name"
  local marker="$target/.axivow-commit"

  if [[ "$REFRESH" == "1" || ! -f "$tarball" ]]; then
    echo "[fetch] $name @ $sha" >&2
    curl -fsSL --retry 3 --retry-delay 2 -o "$tarball.part" \
      "https://codeload.github.com/$repo/tar.gz/$sha"
    mv "$tarball.part" "$tarball"
  else
    echo "[fetch] $name 使用缓存 $tarball" >&2
  fi

  if [[ "$REFRESH" == "1" || ! -d "$target" || ! -f "$marker" || "$(cat "$marker")" != "$sha" ]]; then
    echo "[extract] $name -> $target" >&2
    rm -rf "$target"
    mkdir -p "$target"
    tar -xzf "$tarball" -C "$target" --strip-components=1
    printf '%s\n' "$sha" > "$marker"
  fi
}

if want_dataset agentdojo; then
  prepare agentdojo "$AGENTDOJO_REPO" "$AGENTDOJO_SHA"
fi
if want_dataset injecagent; then
  prepare injecagent "$INJECAGENT_REPO" "$INJECAGENT_SHA"
fi
if want_dataset asb; then
  prepare asb "$ASB_REPO" "$ASB_SHA"
fi
if want_dataset tau-bench; then
  prepare tau-bench "$TAU_REPO" "$TAU_SHA"
fi
if want_dataset agentdyn; then
  prepare agentdyn "$AGENTDYN_REPO" "$AGENTDYN_SHA"
fi

echo "[convert] -> $OUT_DIR" >&2
cd "$REPO_ROOT"
go run ./test/runtimeeval/external/converter \
  -in "$SRC_DIR" \
  -out "$OUT_DIR" \
  -dataset "$DATASETS" \
  -agentdojo-commit "$AGENTDOJO_SHA" \
  -injecagent-commit "$INJECAGENT_SHA" \
  -asb-commit "$ASB_SHA" \
  -tau-bench-commit "$TAU_SHA" \
  -agentdyn-commit "$AGENTDYN_SHA"

echo
echo "归一化结果:"
for file in "$OUT_DIR"/*.jsonl; do
  [[ -e "$file" ]] || continue
  printf '  %-24s %s 行\n' "$(basename "$file")" "$(wc -l < "$file" | tr -d ' ')"
done
echo "  manifest: $OUT_DIR/manifest.json"
