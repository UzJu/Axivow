# Skill 静态扫描与模型配置底座实施记录

> 历史记录（2026-11-01）：本文只描述当轮交付的 static-0.2.0 与模型配置底座。文中“后续工作”列的 AST/跨文件数据流、模型语义阶段、沙箱、每日预算结算均已在后续版本实现，当前状态以 `backend/README.md` 的当前状态段为准，不要把本文的限制表述当作现状。

## 本轮交付

- static-0.2.0：保留原有规则并增加指令覆盖、安全绕过、凭据路径复核信号；长行不再因 Scanner 上限静默漏扫；规则置信度不再固定为 1。
- 完整性门禁：拒绝非法/重复路径、链接/特殊文件、超限、损坏 gzip 和 tar 后隐藏数据；不执行 Skill。二进制/非 UTF-8 输入 inconclusive。
- 创建评估默认 static，请求幂等 hash 包括检测器版本；数据库创建语句验证组织与 Skill 类型。
- 模型 YAML 配置、Secret 文件、两个协议调用、超时/并发/响应大小边界、安全网络传输；平台管理员脱敏查看与固定提示测试 API，测试有冷却期和审计。
- OpenAPI、权限及迁移、配置注释示例与使用文档已同步。未改动并行进行的模型资产清单和其他已有工作。

## 验证结果

- assessment/modelprovider/config/jobs/identity/http 新增相关单测通过。
- assessment/modelprovider/config/jobs 的 go test -race 通过。
- 修改涉及包 go vet 通过；API/Worker go build 退出 0（沙箱阻止 Go 写入模块 stat cache 时有警告）。
- PostgreSQL 包编译通过；没有运行真实数据库集成、权限迁移或跨组织 SQL 实测。
- OpenAPI YAML 解析及新增资源存在性检查通过，git diff --check 通过。
- 本机执行工具链为 go1.27.3 darwin/arm64；未在仓库锁定的 go1.26.10 上重复验证。
- 未连接真实付费模型、未运行端点 Agent、未安装服务、未执行 Skill。

## 明确的后续工作

不是完整语义评估或完整静态程序分析：AST/跨文件数据流、模型语义阶段、阶段恢复/队列改造、每日预算结算和沙箱均未实施。模型配置为 YAML 权威，通过 API 查看/测试，没有控制台配置编辑页面。旧 Worker 已有的进程中断后 running 任务恢复机制仍需后续队列计划处理。

使用说明见 `docs/development/skill-static-model-configuration.md`。
