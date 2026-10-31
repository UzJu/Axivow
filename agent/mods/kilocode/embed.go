// Package modsasset 把仓库中经审查的 Kilo Code 薄插件与清单嵌入 Agent 二进制，
// 确保安装器写入端点的是本仓库实际发布、可审查的制品，而不是另一份手写模板。
//
// plugin.js 是未渲染的模板：安装器会把 STATE_PATH/EXE_PATH/CONFIG_PATH 等
// 常量替换为绝对路径与部署配置值；manifest.yaml 声明与 Kilo 事件目录一致的
// 订阅集合，由 plugin_test.go 校验。
package modsasset

import _ "embed"

// PluginJS 是 Kilo Code 薄插件模板（ES module）。
//
//go:embed plugin.js
var PluginJS string

// Manifest 是 Kilo 插件清单，subscriptions 必须与 runtime 事件目录逐字一致。
//
//go:embed manifest.yaml
var Manifest string
