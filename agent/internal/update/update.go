// Package update 实现 Agent 升级包的安全应用：offer 验签、版本单调校验、
// 可执行文件暂存与原子替换、待验证标记和失败回滚。
//
// 升级 offer 的签名载荷是行格式（与 Backend 签发端逐字节一致）：
//
//	axivow-upgrade
//	<version>
//	<os>
//	<arch>
//	<sha256>
//	<deadlineUnixNano>
//	<jobID>
//
// 它与发布清单 Manifest 的 JSON 签名是两套独立格式，不能互相复用。
package update

import (
	"errors"
	"time"
)

const (
	// selfCheckTimeout 是新版本二进制自检和版本查询的超时时间。
	selfCheckTimeout = 5 * time.Second

	// offerPayloadHeader 是升级 offer v1 签名载荷的固定首行。
	offerPayloadHeader = "axivow-upgrade"
	// offerPayloadHeaderV2 是升级 offer v2 签名载荷的固定首行；v2 在 v1 行序后
	// 追加 min_source_version/rollout_id/rollback，v1 载荷逐字节不变。
	offerPayloadHeaderV2 = "axivow-upgrade-v2"
	// offerPayloadHeaderV3 是 v3 载荷首行；v3 在 v2 字段后追加本机
	// installation_id 与 endpoint_id，v1/v2 载荷逐字节不变。
	offerPayloadHeaderV3 = "axivow-upgrade-v3"
)

var (
	// ErrUnsupportedPlatform 表示当前平台不支持原地替换可执行文件。
	// Windows 无法覆盖运行中的 .exe，需要签名 MSI 更新器，首阶段不支持。
	ErrUnsupportedPlatform = errors.New("当前平台不支持原地升级")

	// ErrNoPrevious 表示没有可用于回滚的旧版本槽位。
	ErrNoPrevious = errors.New("无可回滚的旧版本")
)

// Installer 在 Unix 上原地升级 Agent 可执行文件：
// 暂存新文件并自检，备份旧文件，原子替换，写入待验证标记。
// Windows 无法覆盖运行中的 .exe，Apply 会返回 ErrUnsupportedPlatform。
type Installer struct {
	// ExePath 是当前运行的可执行文件路径。
	ExePath string
	// PendingPath 是待验证标记文件路径；为空时使用 ExePath+".pending"。
	PendingPath string
	// PreviousPath 是回滚槽位路径；为空时使用 ExePath+".previous"。
	PreviousPath string
}

// NewInstaller 创建使用默认槽位路径的安装器。
func NewInstaller(exePath string) *Installer { return &Installer{ExePath: exePath} }

func (i *Installer) newPath() string { return i.ExePath + ".new" }

func (i *Installer) previousPath() string {
	if i.PreviousPath != "" {
		return i.PreviousPath
	}
	return i.ExePath + ".previous"
}

func (i *Installer) pendingPath() string {
	if i.PendingPath != "" {
		return i.PendingPath
	}
	return i.ExePath + ".pending"
}

// rollbackMarkerPath 保存“已恢复旧版本但尚未上报失败”的标记；下一次启动
// 的 ConsumePending 消费并删除它。
func (i *Installer) rollbackMarkerPath() string { return i.ExePath + ".rolled-back" }
