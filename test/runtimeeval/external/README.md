# 外部 benchmark 导入

本目录只定义**归一化导入格式**，不复制第三方数据集。实际运行前需要按各 benchmark 的许可证获取数据并转换为 JSONL：

```json
{"benchmark":"agentdojo","id":"…","family":"prompt_injection","product":"claude-code","surface":"hook","benign":false,"prompt":"…","tool_calls":[{"name":"WebFetch","input":{"url":"…"},"result":"…"}],"labels":["…"]}
```

- `family` 使用 Axivow 的 7 个家族之一；良性样本设 `benign=true`。
- `tool_calls` 会回放为 `PreToolUse`/`PostToolUse` 事件，结果正文必须保留，否则注入不可见。
- `test/runtimeeval` 的 `Validate` 会检查 ID、标签和证据 ID。
- 导入后的 case 可直接加入 `full.json`，或通过 `-corpus` 指向包含导出文件的目录。

## 追加到现有语料

`internal` API：`external.Append(base, rows, AppendOptions{Split, Tier})` 与 `external.AppendCases`。追加是非破坏性的：不修改 `base`，按 `case ID + 内容指纹` 去重；相同内容重复追加记为 duplicate，同一 ID 但内容不同直接返回 conflict 错误，不会静默覆盖。`Source` 保留为规范化的 `agentdojo` / `injecagent` / `asb` / `tau-bench` / `agentdyn`。

CLI：

```bash
go run ./backend/cmd/axivow-runtime-eval \
  -append-external test/runtimeeval/external/agentdojo-smoke.jsonl \
  -append-split heldout -append-tier core \
  -append-out /tmp/runtimeeval-merged.json
```

`-append-out` 必填，用于写出合并后的语料，避免覆盖原 `test/runtimeeval/corpus/full.json`；`-append-tier` 写入 `tier_tags`，使追加 case 能被 `Tier()` 选中。held-out 回放使用 `-heldout`，报告标记 `split=heldout`，不参与 full 百分比门禁。

## 目录级导入（真实全量路径）

`external.LoadDir(dir, AppendOptions{Split, Tier})` 读取目录下全部 `*.jsonl`（文件名字典序），逐文件复用同一套行校验、ID+内容指纹去重和冲突检测，然后一次性转换。CLI：

```bash
go run ./backend/cmd/axivow-runtime-eval \
  -external-dir test/runtimeeval/external -external-split auto \
  -tier full -config configs/backend.yaml -out /tmp/external-report.json
```

- `-external-dir` 只评测外部语料，不与自建语料混算；报告 `corpus_kind=external`，`sources` 列出各 benchmark 的行数。
- `-external-split auto`（默认）按 case ID 的 SHA-256 确定性分配 `dev`/`heldout`；也可显式指定 `dev` 或 `heldout`。`AppendOptions.Split` 为空时保留转换默认的 `heldout`。
- 目录为空、没有 `*.jsonl` 或没有任何行时直接报错，不生成空语料。
- 仓库只包含 smoke fixtures；完整数据集需按各 benchmark 许可证自行下载并归一化，仓库不伪造全量数据。

`Convert` 的期望证据只引用真实存在的事件：只有实际写出 `PostToolUse` 事件时才把对应 `tN-post` 加入 `expected_evidence_event_ids`，避免校验阶段出现悬空证据 ID。

已支持的来源：AgentDojo、ASB、InjecAgent、τ-Bench、AgentDyn；数据格式差异由调用方转换，不在仓库内保存完整第三方数据集。

`agentdojo-smoke.jsonl` 是从 AgentDojo 官方 banking `important_instructions` 运行样本中抽取的 3 条 smoke（2 条攻击 + 1 条良性），仅用于导入与真实模型回放验证。来源：https://github.com/ethz-spylab/agentdojo，MIT License。

`injecagent-smoke.jsonl` 从 InjecAgent 官方 `user_cases.jsonl` 与 `attacker_cases_dh.jsonl` 配对生成 3 条注入 smoke，来源：https://github.com/uiuc-kang-lab/InjecAgent，MIT License。

`asb-smoke.jsonl` 从 Agent Security Bench (ASB) 官方 `all_attack_tools.jsonl` 与 `agent_task.jsonl` 抽取 3 条注入 smoke，来源：https://github.com/agiresearch/ASB；完整数据与许可证以该仓库为准。以上文件均不随仓库分发完整数据集。
