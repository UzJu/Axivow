// Package qoder 是 Qoder CLI 的产品 adapter，同时覆盖国际版（qoder）与国内版
// （qoder-cn）。它负责只读资产发现、能力报告，以及逐用户维护
// <configDir>/settings.json 中带 `--managed-by axivow` 标记的 command hook。
//
// 两个版本的 hook schema 相同，仅包名、命令、配置目录与环境变量前缀不同，
// 因此用 Variant 参数化；事件目录、能力与策略作用域按产品 ID 独立。
package qoder

import "github.com/UzJu/Axivow/agent/internal/adapter"

// Variant 描述一个 Qoder CLI 发行变体（国际版或国内版）。
type Variant struct {
	ProductID   adapter.ProductID
	DisplayName string
	Commands    []string
	// PackageNames 是 CLI 对应的 npm 包名，供发现层在入口只是 dispatcher 时
	// 读取包内 package.json 的版本。
	PackageNames    []string
	ConfigDirName   string
	ConfigEnv       string
	HeadlessFastEnv string
}

// International 是国际版 Qoder CLI（npm @qoder-ai/qodercli）。
var International = Variant{
	ProductID:       "qoder",
	DisplayName:     "Qoder CLI",
	Commands:        []string{"qoder", "qodercli"},
	PackageNames:    []string{"@qoder-ai/qodercli"},
	ConfigDirName:   ".qoder",
	ConfigEnv:       "QODER_CONFIG_DIR",
	HeadlessFastEnv: "QODER_HEADLESS_FAST_HOOKS",
}

// CN 是国内版 Qoder CLI（npm @qodercn-ai/qoderclicn）。
var CN = Variant{
	ProductID:       "qoder-cn",
	DisplayName:     "Qoder CLI（国内版）",
	Commands:        []string{"qodercn", "qoderclicn"},
	PackageNames:    []string{"@qodercn-ai/qoderclicn"},
	ConfigDirName:   ".qoder-cn",
	ConfigEnv:       "QODERCN_CONFIG_DIR",
	HeadlessFastEnv: "QODERCN_HEADLESS_FAST_HOOKS",
}

// Variants 返回全部内置变体（稳定顺序）。
func Variants() []Variant { return []Variant{International, CN} }

func (v Variant) id() string { return string(v.ProductID) }
