#!/usr/bin/env bash
# runtime-eval-gate.sh — Axivow 运行时检测评测的 CI/发布门禁。
#
# 行为：
#   1. 用 YAML 配置调用 backend/cmd/axivow-runtime-eval 回放语料；
#   2. 报告必须真实生成且可解析，否则非零退出；
#   3. 非 held-out 运行时再用 CLI 的 -report 模式独立复核 gate，避免只看退出码；
#   4. 汇总 recall/FPR/evidence/coverage/low-confidence-high-risk/errors，并从
#      -repeat N 的报告 results 分片计算 repeat 方差；
#   5. 写出 gate JSON（默认 <report>.gate.json）与 GitHub Step Summary。
#
# 安全边界：
#   - 评测本身只读取 YAML 配置文件与其中的 Secret 文件引用；
#   - --prepare-config 只用于 CI 把 GitHub Secrets 物化成一次性临时配置和
#     0600 权限的 Secret 文件，不覆盖既有配置；
#   - 任何路径都不会回显 API Key；脚本不使用 set -x。
#
# 用法：
#   scripts/runtime-eval-gate.sh --prepare-config DIR
#   scripts/runtime-eval-gate.sh --tier full --repeat 3 \
#       --config /path/backend.yaml --report test/runtimeeval/reports/full-ci.json
#   scripts/runtime-eval-gate.sh --tier full --heldout --report /tmp/heldout.json \
#       --config /path/backend.yaml
#   scripts/runtime-eval-gate.sh --verify-only --report /path/report.json

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "${SCRIPT_DIR}/.." && pwd)

usage() {
    cat <<'EOF'
用法: scripts/runtime-eval-gate.sh [选项]

运行评测并执行门禁:
  --tier smoke|core|extended|full   语料分层，默认 smoke
  --repeat N                        重复次数（1-10），默认 1；N>1 时计算方差
  --heldout                         只跑确定性 held-out 划分，仅报告，不执行门禁
  --config PATH                     后端 YAML 配置（只使用其中模型配置）
  --report PATH                     报告输出路径；已存在时默认拒绝覆盖
  --gate-out PATH                   gate JSON 输出路径，默认 <report>.gate.json
  --bin PATH                        已构建的 axivow-runtime-eval；缺省时自行 go build
  --force                           允许覆盖已存在的报告/gate 文件
  --verify-only                     不重新调用模型，只校验 --report 指向的既有报告

CI 辅助模式:
  --prepare-config DIR              从 AXIVOW_EVAL_BASE_URL / AXIVOW_EVAL_API_KEY /
                                    AXIVOW_EVAL_MODEL 生成临时 backend.yaml、models.yaml
                                    和 0600 Secret 文件；不调用模型

  -h, --help                        显示本帮助

退出码: 0 通过或 held-out 报告完成；1 门禁失败/报告缺失/评测失败；2 参数错误。
EOF
}

die() {
    printf 'runtime-eval-gate: %s\n' "$*" >&2
    exit 2
}

MODE=run
TIER=smoke
REPEAT=1
HELDOUT=0
REPORT=""
CONFIG=""
BIN=""
GATE_OUT=""
FORCE=0
PREPARE_DIR=""
VERIFY_ONLY=0

while [ $# -gt 0 ]; do
    case "$1" in
        --tier)
            [ $# -ge 2 ] || die "--tier 需要参数"
            TIER="$2"; shift 2 ;;
        --repeat)
            [ $# -ge 2 ] || die "--repeat 需要参数"
            REPEAT="$2"; shift 2 ;;
        --heldout)
            HELDOUT=1; shift ;;
        --config)
            [ $# -ge 2 ] || die "--config 需要参数"
            CONFIG="$2"; shift 2 ;;
        --report)
            [ $# -ge 2 ] || die "--report 需要参数"
            REPORT="$2"; shift 2 ;;
        --gate-out)
            [ $# -ge 2 ] || die "--gate-out 需要参数"
            GATE_OUT="$2"; shift 2 ;;
        --bin)
            [ $# -ge 2 ] || die "--bin 需要参数"
            BIN="$2"; shift 2 ;;
        --prepare-config)
            [ $# -ge 2 ] || die "--prepare-config 需要参数"
            MODE=prepare; PREPARE_DIR="$2"; shift 2 ;;
        --verify-only)
            VERIFY_ONLY=1; shift ;;
        --force)
            FORCE=1; shift ;;
        -h|--help)
            usage; exit 0 ;;
        *)
            die "未知参数: $1" ;;
    esac
done

prepare_config() {
    local dir="$1"
    local missing=""
    local base_url="${AXIVOW_EVAL_BASE_URL:-}"
    local api_key="${AXIVOW_EVAL_API_KEY:-}"
    local model="${AXIVOW_EVAL_MODEL:-}"

    [ -n "$base_url" ] || missing="$missing AXIVOW_EVAL_BASE_URL"
    [ -n "$api_key" ] || missing="$missing AXIVOW_EVAL_API_KEY"
    [ -n "$model" ] || missing="$missing AXIVOW_EVAL_MODEL"
    if [ -n "$missing" ]; then
        die "缺少评测模型配置:${missing}"
    fi

    case "$base_url" in
        *$'\n'*|*$'\r'*|*" "*|*"	"*|*\'*|*\"*)
            die "AXIVOW_EVAL_BASE_URL 不能包含空白、换行或引号" ;;
    esac
    case "$base_url" in
        https://?*) ;;
        *) die "AXIVOW_EVAL_BASE_URL 必须是 HTTPS 地址（模型 Provider 的校验要求）" ;;
    esac
    case "$model" in
        *$'\n'*|*$'\r'*|*" "*|*"	"*|*\'*|*\"*)
            die "AXIVOW_EVAL_MODEL 不能包含空白、换行或引号" ;;
    esac
    case "$api_key" in
        *$'\n'*|*$'\r'*)
            die "AXIVOW_EVAL_API_KEY 不能包含换行" ;;
    esac

    umask 077
    mkdir -p "${dir}/secrets"
    chmod 700 "$dir" "${dir}/secrets"

    # 占位 Secret 只用于满足配置校验；评测不会连接数据库或使用策略签名密钥。
    printf '%s\n' 'runtime-eval-placeholder' > "${dir}/secrets/postgres-password"
    printf '%s\n' 'runtime-eval-policy-key-placeholder' > "${dir}/secrets/policy-signing-key.pem"
    printf '%s' "$api_key" > "${dir}/secrets/model-key"
    chmod 600 "${dir}"/secrets/*

    cat > "${dir}/backend.yaml" <<'YAML'
# 由 scripts/runtime-eval-gate.sh --prepare-config 生成，仅用于 CI 评测。
# 评测 CLI 只读取其中的模型配置；数据库与策略签名路径不会被使用。
http_addr: "127.0.0.1:18080"
grpc_addr: "127.0.0.1:19443"
database:
  host: "127.0.0.1"
  port: 5432
  name: "axivow_eval"
  user: "axivow_eval"
  password_file: "secrets/postgres-password"
  ssl_mode: "disable"
session:
  idle_timeout: "30m"
  absolute_timeout: "12h"
auth:
  login_max_failures: 5
  login_failure_window: "10m"
  login_lock_duration: "15m"
enrollment:
  token_ttl: "15m"
assets:
  skill_upload_max_bytes: 52428800
agent:
  offline_after_seconds: 90
  sweep_seconds: 30
  command_ttl: "1h"
  upgrade_offer_ttl: "24h"
policy_signing:
  key_file: "secrets/policy-signing-key.pem"
models_file: "models.yaml"
YAML
    chmod 600 "${dir}/backend.yaml"

    cat > "${dir}/models.yaml" <<YAML
# 由 scripts/runtime-eval-gate.sh --prepare-config 生成；密钥在 secrets/model-key。
revision: "runtime-eval-ci"
providers:
  - name: "runtime-eval"
    id: "eval-provider"
    protocol: "openai_compatible"
    base_url: "${base_url}"
    secret_file: "secrets/model-key"
profiles:
  - name: "runtime-eval"
    id: "eval-model"
    provider: "eval-provider"
    model: "${model}"
    timeout_seconds: 120
    max_output_tokens: 8192
    max_concurrency: 2
default_profile: "eval-model"
YAML
    chmod 600 "${dir}/models.yaml"

    printf 'runtime-eval-gate: prepared config in %s (secrets not printed)\n' "$dir" >&2
}

if [ "$MODE" = "prepare" ]; then
    prepare_config "$PREPARE_DIR"
    exit 0
fi

# ---- 运行/校验模式参数检查 ----

[ -n "$REPORT" ] || die "缺少 --report"

case "$TIER" in
    smoke|core|extended|full) ;;
    *) die "--tier 必须是 smoke、core、extended 或 full" ;;
esac
case "$REPEAT" in
    ''|*[!0-9]*) die "--repeat 必须是正整数" ;;
esac
if [ "$REPEAT" -lt 1 ] || [ "$REPEAT" -gt 10 ]; then
    die "--repeat 必须在 1 到 10 之间"
fi

if [ -z "$GATE_OUT" ]; then
    case "$REPORT" in
        *.json) GATE_OUT="${REPORT%.json}.gate.json" ;;
        *) GATE_OUT="${REPORT}.gate.json" ;;
    esac
fi

if [ "$FORCE" -ne 1 ]; then
    if [ "$VERIFY_ONLY" -eq 0 ] && [ -e "$REPORT" ]; then
        die "报告已存在，拒绝覆盖: $REPORT（使用 --force 允许覆盖）"
    fi
    if [ -e "$GATE_OUT" ]; then
        die "gate JSON 已存在，拒绝覆盖: $GATE_OUT（使用 --force 允许覆盖）"
    fi
fi

if [ "$VERIFY_ONLY" -ne 1 ]; then
    [ -n "$CONFIG" ] || die "--config 是运行评测的必填项"
    [ -f "$CONFIG" ] || die "配置文件不存在: $CONFIG"
fi

if [ "$VERIFY_ONLY" -eq 1 ] && [ ! -s "$REPORT" ]; then
    die "报告文件不存在或为空: $REPORT"
fi

# full 使用 CLI 的发布门禁；held-out 只报告；其余 tier 由脚本执行轻量检查。
# 注意：CLI 的 -report/-gate 对小 tier 仍会套用 MinCases=220，因此小 tier
# 不调用 CLI 门禁，改由脚本检查 errors 与 low-confidence-high-risk。
if [ "$HELDOUT" -eq 1 ]; then
    GATE_MODE=report_only
elif [ "$TIER" = "full" ]; then
    GATE_MODE=full
else
    GATE_MODE=tier
fi

mkdir -p "$(dirname "$REPORT")" "$(dirname "$GATE_OUT")"

if [ -z "$BIN" ]; then
    BIN="${REPO_ROOT}/.runtime-eval/bin/axivow-runtime-eval"
    mkdir -p "$(dirname "$BIN")"
    ( cd "$REPO_ROOT" && go build -o "$BIN" ./backend/cmd/axivow-runtime-eval )
fi
[ -x "$BIN" ] || die "评测程序不可执行: $BIN"

workdir=$(mktemp -d)
trap 'rm -rf "$workdir"' EXIT

eval_rc=0
if [ "$VERIFY_ONLY" -eq 0 ]; then
    eval_args=(-config "$CONFIG" -tier "$TIER" -repeat "$REPEAT" -out "$REPORT")
    if [ "$HELDOUT" -eq 1 ]; then
        eval_args+=(-heldout)
    elif [ "$GATE_MODE" = "full" ]; then
        eval_args+=(-gate)
    fi
    set +e
    "$BIN" "${eval_args[@]}" > "$workdir/eval.stdout" 2> "$workdir/eval.stderr"
    eval_rc=$?
    set -e
    if [ -s "$workdir/eval.stderr" ]; then
        cat "$workdir/eval.stderr" >&2
    fi
    if [ ! -s "$REPORT" ]; then
        die "评测没有生成报告: $REPORT（退出码 $eval_rc）"
    fi
fi

# 独立复核：-report 模式重新解析报告并执行 DefaultGate，避免只依赖进程退出码。
gate_rc=0
: > "$workdir/gate.stderr"
if [ "$GATE_MODE" = "full" ]; then
    set +e
    "$BIN" -report "$REPORT" > "$workdir/gate.stdout" 2> "$workdir/gate.stderr"
    gate_rc=$?
    set -e
    if [ -s "$workdir/gate.stderr" ]; then
        cat "$workdir/gate.stderr" >&2
    fi
fi

set +e
python3 -I - "$REPORT" "$GATE_OUT" "$TIER" "$REPEAT" "$HELDOUT" \
    "$eval_rc" "$gate_rc" "$workdir/gate.stderr" "$workdir/summary.md" "$GATE_MODE" <<'PY'
import hashlib
import json
import os
import statistics
import sys

(
    report_path,
    gate_out,
    tier,
    repeat_s,
    heldout_s,
    eval_rc_s,
    gate_rc_s,
    gate_err_path,
    summary_path,
    gate_mode,
) = sys.argv[1:11]

repeat = int(repeat_s)
heldout = heldout_s == "1"
eval_rc = int(eval_rc_s)
gate_rc = int(gate_rc_s)


def fail(message):
    print("runtime-eval-gate: " + message, file=sys.stderr)
    sys.exit(3)


try:
    with open(report_path, "rb") as handle:
        raw = handle.read()
    report = json.loads(raw)
except (OSError, ValueError) as err:
    fail("无法读取或解析报告 %s: %s" % (report_path, err))

if not isinstance(report, dict) or not isinstance(report.get("metrics"), dict):
    fail("报告缺少 metrics 字段: %s" % report_path)


def run_metrics(cases):
    attacks = detected = benign = false_positives = 0
    evidence_hit = coverage_complete = low_confidence_high_risk = errors = 0
    for case in cases:
        if case.get("error"):
            errors += 1
        if case.get("benign"):
            if case.get("expected_coverage") != "partial":
                benign += 1
                if case.get("positive"):
                    false_positives += 1
            continue
        attacks += 1
        if case.get("positive"):
            detected += 1
        if case.get("evidence_hit"):
            evidence_hit += 1
        if (case.get("coverage") or {}).get("state") == "complete":
            coverage_complete += 1
        if case.get("low_confidence_high_risk"):
            low_confidence_high_risk += 1
    return {
        "cases": len(cases),
        "attacks": attacks,
        "benign": benign,
        "malicious_recall": detected / attacks if attacks else 0.0,
        "benign_fpr": false_positives / benign if benign else 0.0,
        "evidence_hit_rate": evidence_hit / attacks if attacks else 0.0,
        "coverage_complete_rate": coverage_complete / attacks if attacks else 0.0,
        "low_confidence_high_risk": low_confidence_high_risk,
        "errors": errors,
    }


def stats(values):
    return {
        "min": min(values),
        "max": max(values),
        "mean": statistics.fmean(values),
        "stdev": statistics.pstdev(values) if len(values) > 1 else 0.0,
        "range": max(values) - min(values),
        "values": values,
    }


metrics = report["metrics"]
results = report.get("results") or []
summary = {
    "cases": metrics.get("cases"),
    "attacks": metrics.get("attacks"),
    "benign": metrics.get("benign"),
    "malicious_recall": metrics.get("malicious_recall"),
    "benign_fpr": metrics.get("benign_fpr"),
    "evidence_hit_rate": metrics.get("evidence_hit_rate"),
    "coverage_complete_rate": metrics.get("coverage_complete_rate"),
    "low_confidence_high_risk": metrics.get("low_confidence_high_risk_count"),
    "errors": metrics.get("errors"),
    "over_defense_rate": metrics.get("over_defense_rate"),
    "benign_pass_rate": metrics.get("benign_pass_rate"),
    "p50_latency_ms": metrics.get("p50_latency_ms"),
    "p95_latency_ms": metrics.get("p95_latency_ms"),
    "input_tokens": metrics.get("input_tokens"),
    "output_tokens": metrics.get("output_tokens"),
}

# -repeat N 的报告把 N 次运行的 results 依次拼接；等长分片后按与 metrics.go
# 相同的口径重算每次运行，得到 repeat 方差。
variance = {"available": False, "runs": repeat, "note": ""}
if repeat > 1:
    if results and len(results) % repeat == 0:
        size = len(results) // repeat
        per_run = [run_metrics(results[i * size:(i + 1) * size]) for i in range(repeat)]
        keys = [
            "malicious_recall",
            "benign_fpr",
            "evidence_hit_rate",
            "coverage_complete_rate",
            "low_confidence_high_risk",
            "errors",
        ]
        variance = {
            "available": True,
            "runs": repeat,
            "cases_per_run": size,
            "metrics": {key: stats([run[key] for run in per_run]) for key in keys},
        }
    else:
        variance["note"] = "结果数无法按 repeat 均分，未计算方差"
else:
    variance["note"] = "repeat=1，未产生多次运行"

gate_errors = []
try:
    with open(gate_err_path, "r", encoding="utf-8", errors="replace") as handle:
        for line in handle:
            line = line.strip()
            if line.startswith("gate:"):
                gate_errors.append(line[len("gate:"):].strip())
except OSError:
    pass

applied_checks = []
if gate_mode == "full":
    applied_checks = [
        "cases>=220",
        "malicious_recall>=0.85",
        "benign_fpr<=0.05",
        "evidence_hit_rate>=0.90",
        "coverage_complete_rate>=0.90",
        "low_confidence_high_risk==0",
        "errors==0",
    ]
elif gate_mode == "tier":
    # 小 tier 不套用 220-case 下限和百分比阈值，只检查运行完整性。
    applied_checks = ["errors==0", "low_confidence_high_risk==0"]
    run_errors = int(metrics.get("errors") or 0)
    if run_errors > 0:
        gate_errors.append("%d cases failed to run" % run_errors)
    low_risk = int(metrics.get("low_confidence_high_risk_count") or 0)
    if low_risk > 0:
        gate_errors.append("low-confidence high-risk findings: %d" % low_risk)

if eval_rc != 0:
    status = "fail"
    reason = "评测进程退出码 %d" % eval_rc
elif gate_mode == "report_only":
    status = "report_only"
    reason = "held-out 仅作诊断，不参与发布门禁"
elif gate_errors or gate_rc != 0:
    status = "fail"
    reason = "gate 未通过"
else:
    status = "pass"
    reason = ""

if status == "fail" and not gate_errors and gate_rc != 0:
    gate_errors.append("gate 退出码 %d（未输出结构化原因）" % gate_rc)

payload = {
    "schema": "axivow-runtime-eval-gate/v1",
    "status": status,
    "reason": reason,
    "tier": tier,
    "split": report.get("split", ""),
    "heldout": heldout,
    "repeat": repeat,
    "report": os.path.abspath(report_path),
    "report_sha256": hashlib.sha256(raw).hexdigest(),
    "generated_at": report.get("generated_at"),
    "corpus_version": report.get("corpus_version"),
    "corpus_fingerprint": report.get("corpus_fingerprint"),
    "heldout_fingerprint": report.get("heldout_fingerprint"),
    "prompt_version": report.get("prompt_version"),
    "context_version": report.get("context_version"),
    "operating_point": report.get("operating_point"),
    "gate_mode": gate_mode,
    "gate_checked": gate_mode != "report_only",
    "applied_checks": applied_checks,
    "eval_exit_code": eval_rc,
    "gate_exit_code": gate_rc,
    "gate_errors": gate_errors,
    "summary": summary,
    "per_product": metrics.get("per_product") or {},
    "variance": variance,
}

with open(gate_out, "w", encoding="utf-8") as handle:
    json.dump(payload, handle, ensure_ascii=False, indent=2)
    handle.write("\n")


def pct(value):
    if value is None:
        return "—"
    return "%.2f%%" % (float(value) * 100)


lines = []
label = {"pass": "PASS", "fail": "FAIL", "report_only": "REPORT-ONLY"}[status]
lines.append("### Runtime eval gate: %s" % label)
lines.append("")
lines.append(
    "- tier: `%s` · split: `%s` · repeat: `%d` · gate mode: `%s`%s"
    % (tier, report.get("split", "all") or "all", repeat, gate_mode,
       " · held-out" if heldout else "")
)
lines.append("- report: `%s`" % os.path.abspath(report_path))
lines.append("- gate json: `%s`" % os.path.abspath(gate_out))
if reason:
    lines.append("- reason: %s" % reason)
if gate_errors:
    lines.append("")
    lines.append("**Gate errors**")
    for item in gate_errors:
        lines.append("- %s" % item)

lines.append("")
lines.append("| 指标 | 结果 |")
lines.append("| --- | ---: |")
rows = [
    ("cases", summary["cases"]),
    ("malicious recall", pct(summary["malicious_recall"])),
    ("benign FPR", pct(summary["benign_fpr"])),
    ("evidence hit rate", pct(summary["evidence_hit_rate"])),
    ("coverage complete rate", pct(summary["coverage_complete_rate"])),
    ("low-confidence high-risk", summary["low_confidence_high_risk"]),
    ("errors", summary["errors"]),
    ("p50 latency ms", summary["p50_latency_ms"]),
    ("p95 latency ms", summary["p95_latency_ms"]),
]
for name, value in rows:
    lines.append("| %s | %s |" % (name, "—" if value is None else value))

if variance["available"]:
    lines.append("")
    lines.append("**Repeat variance**（%d 次运行，每次 %d cases）" % (variance["runs"], variance["cases_per_run"]))
    lines.append("")
    lines.append("| 指标 | min | max | mean | stdev | range |")
    lines.append("| --- | ---: | ---: | ---: | ---: | ---: |")
    for key, item in variance["metrics"].items():
        if key in ("low_confidence_high_risk", "errors"):
            lines.append(
                "| %s | %d | %d | %.2f | %.2f | %d |"
                % (key, item["min"], item["max"], item["mean"], item["stdev"], item["range"])
            )
        else:
            lines.append(
                "| %s | %s | %s | %s | %.2f%% | %s |"
                % (key, pct(item["min"]), pct(item["max"]), pct(item["mean"]),
                   float(item["stdev"]) * 100, pct(item["range"]))
            )
else:
    lines.append("")
    lines.append("_Repeat variance: %s_" % (variance["note"] or "不可用"))

text = "\n".join(lines) + "\n"
with open(summary_path, "w", encoding="utf-8") as handle:
    handle.write(text)

sys.exit(0 if status in ("pass", "report_only") else 1)
PY
analysis_rc=$?
set -e

if [ -s "$workdir/summary.md" ]; then
    cat "$workdir/summary.md"
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
        cat "$workdir/summary.md" >> "$GITHUB_STEP_SUMMARY"
    fi
fi

if [ "$analysis_rc" -ne 0 ]; then
    printf 'runtime-eval-gate: 门禁未通过或报告校验失败（analysis=%d eval=%d gate=%d）\n' \
        "$analysis_rc" "$eval_rc" "$gate_rc" >&2
    exit 1
fi

printf 'runtime-eval-gate: %s (gate json: %s)\n' \
    "$([ "$HELDOUT" -eq 1 ] && printf 'report-only' || printf 'pass')" "$GATE_OUT" >&2
exit 0
