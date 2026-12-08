# Skill 静态检测与全局 AI 模型配置

## 全局配置入口

左侧“系统管理 → 系统配置”，页面内“AI 模型”选项卡，路由 `/system/settings`。全局模型目录包含供应商连接、模型和默认模型，与 Skill 等具体业务无关。供应商 API Key 通过表单 write-only 提交并保存为受控 Secret 文件，不回显；修改连接时留空保留原凭据。模型可复用一个连接。

新增供应商 → 添加模型 → 测试连接 → 选择全局默认模型。未指定模型的业务通过 modelprovider.Service.Generate(ctx, "", system, input) 复用默认模型，也可传 Profile ID 使用显式模型。ResolveProfile 提供统一解析。当前支持文本生成与 embedding Profile（OpenAI 兼容 `/embeddings`，用于语义检测的检索/向量用途）；未实现的图像、语音能力不在界面中宣称支持。

后台配置唯一权威仍是 YAML：backend.yaml 的 models_file 指向独立文件，API 原子发布 revision，Worker 自动读取新版本；控制台通过结构化 API 提交，用户不需要编辑 YAML。ETag 与跨进程文件锁防止覆盖其他管理员的更新。凭据只以文件引用进入 YAML；Unix 权限为 0600。API/Worker 必须共享配置与 Secret 目录。

管理接口：

- GET/PUT `/api/v1/system/model-configuration`：查看/结构化保存全局目录，分别要求 models:read/write。
- POST `/api/v1/system/model-profiles/{id}/test`：固定合成输入，校验输出，要求 models:test；可能产生模型费用。

目前仅平台管理员可管理。所有修改使用现有登录与 CSRF，记录审计且不写入请求正文或密钥。旧开发接口 `/model-configuration` 与 `/model-profiles/{id}/test` 仅作兼容别名。

连接强制 HTTPS、禁止重定向及环境代理，DNS 结果先验证后连接；私网自托管地址通过高级连接设置明确批准范围。超时、并发、最大输出与每日 token 额度在模型高级设置；每日额度由 PostgreSQL 事务预留，未知调用消耗保守保留，不把它当精确供应商账单。

## Skill 是独立调用方

POST `/api/v1/assessments` 传 asset_version_id 与 static/ai/sandbox。未选检测器默认 static。AI 检测捕获全局模型版本、配置 hash 与选定 Profile，配置变更后排队任务不会静默切换模型，需要重新发起评估。模型配置本身没有 Skill 专属字段。

API 与独立 Worker 均需启动。静态扫描限制单文件 4MiB、总量 32MiB、条目 2048；非法/重复路径、链接、特殊文件、损坏归档会失败；二进制/非 UTF-8 输入 inconclusive。AI 逐块检查并验证原文文件/行号/证据；不能完成覆盖或模型输出无效则 inconclusive。completed 不等于安全认证。

任务有 attempt、配置快照和 execution_details；进程中断超过 15 分钟可恢复，最多 3 次，旧 attempt 不能覆盖新结果。POST `/api/v1/assessments/{id}/cancel` 请求取消，Worker 检查后中止调用；取消不能撤销已经发生的外部副作用。

沙箱使用独立 Linux Runner（代码位于 backend/cmd/axivow-sandbox-runner 与 deployments/sandbox-runner）。未部署或未通过真实节点验证时不得宣称沙箱已经可生产运行；模型配置页面不承担沙箱部署管理。

交互研究与依据见 [全局模型设置设计](../design/security/global-model-settings.md)。
