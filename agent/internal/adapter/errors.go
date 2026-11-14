package adapter

import "errors"

// ErrProductNotInstalled 表示当前机器没有安装某产品 CLI，适配器无法执行
// 需要调用该 CLI 的操作。安装/卸载汇总应将其视为 skipped，而不是失败。
var ErrProductNotInstalled = errors.New("产品 CLI 未安装")
