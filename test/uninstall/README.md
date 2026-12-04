# Axivow 卸载验证

基线为 c07c523。测试环境日期为 2026-12-05。Windows 工作树使用临时文件、服务管理器替身和独立回环 PostgreSQL。

## 复现

在基线注入成功的文件清理结果和失败的服务管理器调用。TestRemoteUninstallServiceFailureCannotReportSuccess 捕获到 EXECUTING 和 SUCCEEDED。基线发送这两个回报后才尝试移除服务。Windows 安装目录中登记重启后删除的文件也被计入成功。

## 状态与权限

- 端点页提交卸载请求。通过现有端点撤销权限与双审批策略后，平台签名并投递命令。端点收到命令后回报受理。
- Linux 注销安装器管理的 systemd 单元，并检查服务单元文件和 Agent 文件已移除。报告进程在回报后退出。Windows SCM 删除、macOS launchd 停止和重启后文件删除若仍待完成，平台记录为清理未完成。
- 缺少系统核验证据的旧版成功回报归入待核验。已受理后心跳超时显示失联。平台接收核验结果后，在同一事务中更新动作、端点状态并清空安装令牌。
- 机器级 purge 检查有效 OS 管理员权限。非管理员请求在清理前被拒绝，拒绝事件写入当前用户的缓冲。配置了用户缓冲采集的端点恢复在线时补报，平台按事件去重。

## 本地验证

- TestRemoteUninstallServiceFailureCannotReportSuccess、TestScheduledUninstallRemovalIsPartial、TestRemoteUninstallUsesUnifiedPurge 和临时文件夹中的 purge 用例通过。Windows 跳过依赖 Unix 目录权限的 chmod 用例。Windows 的 Agent app 整包测试在基线受未按平台隔离的 syscall.Kill 编译错误影响，卸载用例用筛选源文件运行。
- Go 包测试通过，覆盖 backend/internal/transport/http、backend/internal/transport/agentgrpc、backend/internal/runtime 和 agent/cmd/axivow-agent。用例包含无权请求、授权请求进入审批、有效审批后投递、无核验证据的旧回报、延迟删除和晚到回执。
- TestIsolatedUninstallLifecycleAndOfflineDenialReplay 使用独立的 127.0.0.1:55491 PostgreSQL 通过。覆盖请求与投递状态、受理后失联、重连、告警重放去重、核验后的令牌清空和晚到心跳。用 AXIVOW_UNINSTALL_FIXTURE_PORT 指定专用实例运行。测试会应用迁移并写入夹具。
- Linux amd64 和 macOS arm64 Agent 交叉构建通过。两处页面通过 Biome lint。浏览器和前端全量构建未测试。

## 覆盖边界

原生 Windows SCM、macOS launchd、Linux systemd、真实提权交互和重启后文件检查未做实机验证。Windows 与 macOS 的延迟项没有自动二次核验。连接中断可能丢失卸载终态回报，平台会保留未确认状态。用户事件缓冲可能被该用户修改或清除。此次未修改历史端点的卸载状态。
