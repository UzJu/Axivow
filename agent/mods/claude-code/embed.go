// Package modsasset 把仓库中经审查的 Claude Code Mods 插件文件嵌入 Agent 二进制，
// 确保安装器写入端点的是本仓库实际发布、可审查的制品，而不是另一份手写模板。
//
// Claude Code 加载的是 hooks/register.js 与 hooks/hooks.json；src/index.ts 是
// 同一逻辑的 TypeScript 源，供类型检查与审阅。
package modsasset

import _ "embed"

// RegisterJS 是官方 hooks module（ES module），导出 register(on, options)。
//
//go:embed hooks/register.js
var RegisterJS string

// HooksJSON 是 hooks/hooks.json，其中 "modules": ["./register.js"] 声明该 mod。
//
//go:embed hooks/hooks.json
var HooksJSON string
