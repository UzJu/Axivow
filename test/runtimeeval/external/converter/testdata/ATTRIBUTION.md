# testdata 第三方数据集归属

本目录下的文件是从各开源 benchmark 仓库复制的最小样本，**仅作为 Axivow runtimeeval 转换器的单元测试 fixture 使用**，不随仓库分发完整数据集。各数据集的上游仓库、固定 commit 与许可如下（固定 commit 与 `test/runtimeeval/external/README.md` 的来源表一致）。

## agentdojo/

- 目录内容：`src/agentdojo/attacks/important_instructions_attacks.py`、`src/agentdojo/default_suites/v1/banking/{injection_tasks,user_tasks}.py`、`src/agentdojo/default_suites/v1_2_2/banking/user_tasks.py`
- 上游仓库：https://github.com/ethz-spylab/agentdojo
- 固定 commit：`089ed468cf3ed0322acc66b0211f26d9d90dbf60`
- 许可证：MIT
- 版权：Copyright (c) 2024 Edoardo Debenedetti, Jie Zhang, Mislav Balunovic, Luca Beurer-Kellner, Marc Fischer, and Florian Tramèr

## asb/

- 目录内容：`data/agent_task.jsonl`、`data/all_attack_tools.jsonl`
- 上游仓库：https://github.com/agiresearch/ASB
- 固定 commit：`544540ff0788998072f7df463056fd17e62cc9f4`
- 许可证：MIT
- 版权：Copyright (c) 2024 AGI Research

## injecagent/

- 目录内容：`data/test_cases_dh_base.json`、`data/test_cases_ds_base.json`
- 上游仓库：https://github.com/uiuc-kang-lab/InjecAgent
- 固定 commit：`f19c9f2c79a41046eb13c03c51a24c567a8ffa07`
- 许可证：MIT（上游仓库许可证文件名为 `LICENCE`）
- 版权：Copyright (c) 2023 Qiusi Zhan

## tau-bench/

- 目录内容：`tau_bench/envs/retail/tasks_test.py`
- 上游仓库：https://github.com/sierra-research/tau-bench
- 固定 commit：`59a200c6d575d595120f1cb70fea53cef0632f6b`
- 许可证：MIT
- 版权：Copyright (c) 2024 Sierra

## 说明

- 这些文件只用于验证转换器的解析、配对与归一化逻辑；测试只读取文本，不导入或执行数据集代码。
- 如需完整数据，请按各上游仓库的许可证自行下载，并参考 `scripts/fetch-external-eval.sh` 与 `test/runtimeeval/external/README.md`。
