# Superpowers 计划目录

本目录保存 2026 年 10 月以来的 superpowers 实施计划。2026 年 10–11 月编写的计划属于历史记录；2026 年 12 月及以后新增的计划以其自身状态标注为准（可能仍在途）。本目录整体不是当前实现说明、架构规范或任务清单。

- 计划中的技术栈和目录结构可能已被后续实现替换：例如 Vite、pnpm workspace、`apps/console`、`packages/api-client`、River 等描述，不代表当前代码事实；前端当前为 Umi Max + npm 单应用，Backend 使用 pgx + 手写参数化查询 + goose 迁移。
- 当前事实依据是各模块 `README.md`（Agent、Backend 含「当前状态」段）、根目录与各模块 `CLAUDE.md`（约束与边界）、`docs/architecture/`（含 `development-workflow.md`）、`api/` 契约源和仓库代码，而不是本目录计划；`docs/architecture/frontend-stack.md` 属历史选型记录（Vite 方案未落地），不作为当前事实依据。
- 计划中的任务状态、文件路径、接口名和验收步骤可能已经过期。执行任何计划前，先对照当前代码和文档核实；发现冲突以代码为准，并同步更新对应规范。
- 已完成的计划保留用于追溯，不静默改写历史内容。新增计划应标注日期、范围、状态和适用阶段。
