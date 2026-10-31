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
		Observable:   []string{"process", "file", "network_socket"},
		Blocking:     []string{"claude_hooks", "claude_mods", "stop_axivow_process"},
		Gaps: []string{
			"不请求 Endpoint Security entitlement 或 Network Extension",
			"受系统 TCC/FDA 限制时明确 permission_denied",
			"文件观察当前为轮询扫描，未接入 FSEvents，可能合并或漏掉瞬时变更",
			"FSEvents 按目录树报告且可能合并/丢事件，需周期对账",
		},
	},
	{
		OS:           "windows",
		MinOSVersion: "Windows 10 / Server 2016",
		Permissions:  []string{"进程快照（Toolhelp）", "网络表读取（iphlpapi）", "文件系统访问（用户授权目录）"},
		Observable:   []string{"process", "file", "network_socket"},
		Blocking:     []string{"claude_hooks", "claude_mods", "terminate_managed_process"},
		Gaps: []string{
			"不安装 WFP callout / 内核驱动",
			"无权限读取的 PID 不提供可执行路径，显示覆盖缺口",
			"GetExtendedTcpTable/GetExtendedUdpTable 是采样快照，不等价逐连接审计",
			"文件观察使用 ReadDirectoryChangesW 子树通知，目录不可打开时回退轮询",
			"Windows 实现已编译并具备最小功能，但尚未在 Windows 实机完成安装、注册、心跳、事件 ACK/断线续传、策略同步、Observe/Block 配置、远程升级回滚和卸载清理验收；验收前不得对外宣称已验证支持",
		},
	},
	{
		OS:           "linux",
		MinOSVersion: "kernel 3.2+ (amd64)",
		Permissions:  []string{"/proc 读取", "inotify 文件变更"},
		Observable:   []string{"process", "file", "network_socket"},
		Blocking:     []string{"claude_hooks", "claude_mods", "terminate_managed_process"},
		Gaps: []string{
			"不要求 eBPF、fanotify 权限或 root 内核模块",
			"inotify 不报告触发进程，存在文件系统/队列缺口",
			"缺权限时降级并明确报告",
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
