package adapter

import "errors"

// ErrProductNotInstalled 表示当前机器没有安装某产品 CLI，适配器无法执行
// 需要调用该 CLI 的操作。安装/卸载汇总应将其视为 skipped，而不是失败。
var ErrProductNotInstalled = errors.New("产品 CLI 未安装")

// ErrProductUnsupported 表示产品已安装，但版本或运行配置不支持 Axivow
// 接入（例如版本低于最低要求）。与缺失产品一样，安装汇总应报告 skipped，
// 不能当作安装失败。
var ErrProductUnsupported = errors.New("产品版本或配置不支持 Axivow 接入")
