# 全局 AI 模型配置：设计纠正与交互依据

## 边界

模型配置是系统级共享资源，入口为“系统管理 → 系统配置 → AI 模型”。供应商连接负责协议、地址和凭据；模型负责远端模型 ID 与调用参数；全局默认模型供未显式指定模型的业务复用。全局配置没有 Skill 专属字段。Skill 评估、运行时分析、审计摘要等是调用方，持有各自提示词、输入授权和结果校验，不能反向污染模型目录。

通用服务提供 ResolveProfile(id) 与 Generate(ctx, profileID, system, input)，profileID 为空时使用全局默认模型。当前模型底座支持文本生成与 embedding Profile（embedding 用于语义检测的检索/向量用途），不把尚未实现的图像/语音接口展示为可用能力。

## 官方产品调研（2026-11-01）

- [Dify Model Providers](https://docs.dify.ai/en/cloud/use-dify/workspace/model-providers)：模型共享、供应商凭据管理、默认模型。采用供应商与模型分层，不照搬 Marketplace 或付费模型积分。
- [Open WebUI Connections](https://docs.openwebui.com/getting-started/quick-start/connect-a-provider/) 与 [Admin Settings](https://docs.openwebui.com/getting-started/quick-start/settings/)：管理员配置实例级连接，再由功能选择模型。采用系统级入口，不创建个人连接或个人 API Key 旁路。
- [LiteLLM Model Management](https://docs.litellm.ai/docs/proxy/model_management)：模型表格、可复用凭据、编辑、连接测试、高级参数及单一配置权威。采用明确的操作状态与可复用连接；不复制其数据库与文件双来源覆盖关系。

这是基于官方文档及其界面截图链接的交互研究，不是部署后的产品可用性对比测试。

## 页面结构与操作

1. 默认模型：独立选择器，解释“业务未指定时使用”；没有模型时说明先添加连接和模型。
2. 供应商连接：卡片展示名称、协议、地址、凭据是否保存及关联模型数量。凭据已保存不表示连接测试成功。
3. 模型目录：表格展示显示名称/远端 ID、供应商、默认标签、真实测试结果与操作。只有执行过测试才显示通过/失败。
4. 新增/编辑：短表单；供应商输入名称、协议、API 地址、write-only API Key；编辑留空保留凭据。模型输入显示名、供应商与远端 ID。超时、并发、输出及额度折叠在高级设置。
5. 依赖约束：存在关联模型时不能删除供应商；默认模型必须先取消默认才能删除；失败保留弹窗与输入；保存成功、测试结果各自明确反馈。

没有以 YAML 编辑器作为用户主流程。后端仍以 YAML 为配置权威，服务端生成 revision 并使用 ETag 防止覆盖；密钥落受控 0600 Secret 文件，YAML 只保留引用，响应与日志不回显密钥。旧凭据轮换后不自动销毁，防止撤回中的旧任务失去凭据；需要部署侧按留存策略清理未引用文件。

## UI 技能应用

ui-ux-pro-max：采用显式标签、渐进展示、保存反馈、独立错误提示和响应式布局；沿用 Axivow 既有 Ant Design 视觉体系。设计系统搜索的泛化营销页建议不适用本次后台设置页，未采纳。组件 API 使用本机 antd 离线元数据核对。
