// Package platform 定义逐 OS 的探针能力声明。OS 专属采集/控制实现在子包，这里只声明
// 权限、可观察字段、阻断动作与已知缺口，供 Backend 展示能力矩阵，绝不把未验证能力标为支持。
package platform

// Descriptor 声明一个 OS 的探针能力。数值按 Task 5 的逐 OS 能力表填写。
type Descriptor struct {
	OS           string   `json:"os"`
	MinOSVersion string   `json:"min_os_version"`
	Permissions  []string `json:"permissions"`
	Observable   []string `json:"observable"`
	Blocking     []string `json:"blocking"`
	Gaps         []string `json:"gaps"`
}

// Descriptors 是三个平台的能力声明（数据表，不依赖系统 API）。
var Descriptors = []Descriptor{
	{
		OS:           "darwin",
		MinOSVersion: "macOS 12",
		Permissions:  []string{"文件系统访问（用户授权目录）", "进程枚举（ps 只读命令）", "网络采样（lsof 只读命令）"},
		Observable:   []string{"process(pid,ppid,uid,start_time,cmdline)", "file(create,write,remove,rename,chmod)", "network_socket(local,remote,state,pid,uid)"},
		Blocking:     []string{"claude_hooks", "claude_mods", "stop_axivow_process"},
		Gaps: []string{
			"不请求 Endpoint Security entitlement 或 Network Extension；进程/文件/网络采集均不需要 root",
			"受系统 TCC/FDA 限制时明确 permission_denied",
			"argv 边界不可得（ps 只提供命令行字符串）；受保护进程字段可能缺失",
			"文件观察当前为轮询扫描（watch_mode=polling），未接入 FSEvents，不观察 access/open，不提供触发 PID",
			"网络只有 socket 采样：不采集 DNS/SNI，不做出口阻断",
		},
	},
	{
		OS:           "windows",
		MinOSVersion: "Windows 10 / Server 2016",
		Permissions:  []string{"进程快照（Toolhelp）", "进程查询（PROCESS_QUERY_LIMITED_INFORMATION）", "网络表读取（iphlpapi）", "文件系统访问（用户授权目录）"},
		Observable:   []string{"process(pid,ppid,sid,start_time,cmdline)", "file(create,write,remove,rename)", "network_socket(local,remote,state,pid)"},
		Blocking:     []string{"claude_hooks", "claude_mods", "terminate_managed_process"},
		Gaps: []string{
			"不安装 WFP callout / 内核驱动；采集不需要管理员，但受保护进程字段会缺失并标 coverage",
			"无权限读取的 PID 不提供可执行路径/命令行/SID/启动时间，显示覆盖缺口",
			"GetExtendedTcpTable/GetExtendedUdpTable 是采样快照，不等价逐连接审计；不提供 SID、DNS/SNI",
			"文件观察使用 ReadDirectoryChangesW 子树通知，不观察 access/open、不提供触发 PID；目录不可打开时回退轮询",
			"Windows 实现已编译并具备最小功能，但尚未在 Windows 实机完成安装、注册、心跳、事件 ACK/断线续传、策略同步、Observe/Block 配置、远程升级回滚和卸载清理验收；验收前不得对外宣称已验证支持",
		},
	},
	{
		OS:           "linux",
		MinOSVersion: "kernel 3.2+ (amd64)",
		Permissions:  []string{"/proc 读取", "inotify 文件变更"},
		Observable:   []string{"process(pid,ppid,uid,start_time,cmdline,argv)", "file(create,write,remove,rename,chmod,access,open)", "network_socket(local,remote,state,pid,uid)"},
		Blocking:     []string{"claude_hooks", "claude_mods", "terminate_managed_process"},
		Gaps: []string{
			"不要求 eBPF、fanotify 权限或 root 内核模块；fanotify 提供触发 PID 需 CAP_SYS_ADMIN，本批不启用",
			"inotify 不报告触发进程，存在文件系统/队列缺口；监听数与事件速率有上限，溢出记 coverage",
			"其他用户进程的 /proc/<pid> 细节可能不可读，缺权限时字段留空并标 coverage",
			"网络只有 /proc/net 采样：不采集 DNS/SNI，不做出口阻断",
		},
	},
}

// ForOS 返回指定 OS 的能力声明。
func ForOS(osName string) (Descriptor, bool) {
	for _, d := range Descriptors {
		if d.OS == osName {
			return d, true
		}
	}
	return Descriptor{}, false
}
