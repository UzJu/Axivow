// Package claudecode 是 Claude Code 的首批产品 adapter。
// 该包当前仅声明 adapter 元数据，不代表 Hooks/Mods 已可运行。
package claudecode

import "github.com/UzJu/Axivow/agent/internal/adapter"

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          "claude-code",
		DisplayName: "Claude Code",
		Lifecycle:   adapter.LifecycleScaffold,
		Version:     "0.1.0",
	}
}
