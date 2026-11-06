package deepseekharness

// 指令文件静态发现。上游 agent-instructions 的候选：
//   - 用户全局：<DSH_HOME>/AGENTS.md、<DSH_AGENTS_HOME>/AGENTS.md
//   - 项目：从工作目录向项目根逐级的 AGENTS.md/CLAUDE.md 与
//     AGENTS.local.md/CLAUDE.local.md
//
// 静态存在只证明候选文件在磁盘上；是否在本轮模型请求中真正注入，只有运行时
// 来源事件才能证明。因此这里只记录 candidate=true、loaded=false 与哈希。

import (
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	maxInstructionFiles = 512
	maxInstructionBytes = 2 << 20
	// 没有项目根标记时只向上两级，避免从工作目录一路扫到盘符根。
	maxAncestorDepth = 3
)

var instructionCandidates = []string{"AGENTS.md", "CLAUDE.md"}
var localInstructionCandidates = []string{"AGENTS.local.md", "CLAUDE.local.md"}

// discoverInstructions 返回候选指令资产与完整性。
func discoverInstructions(opts Options, now time.Time) ([]inventory.Asset, bool, map[string]string) {
	assets := []inventory.Asset{}
	complete := true
	coverage := map[string]string{}
	seen := map[string]bool{}
	add := func(dir, source string, names []string) {
		for _, name := range names {
			if len(assets) >= maxInstructionFiles {
				complete = false
				coverage["instructions"] = "候选指令文件超过采集上限，剩余未采集"
				return
			}
			path := filepath.Join(dir, name)
			if seen[path] {
				continue
			}
			seen[path] = true
			info, err := os.Stat(path)
			if err != nil {
				if !os.IsNotExist(err) {
					complete = false
					coverage["instructions"] = "部分指令候选不可读：" + dir
				}
				continue
			}
			if info.IsDir() || info.Size() > maxInstructionBytes {
				complete = false
				coverage["instructions"] = "指令候选超出大小上限或不是文件：" + path
				continue
			}
			data, err := opts.ReadFile(path)
			if err != nil {
				complete = false
				coverage["instructions"] = "部分指令候选不可读：" + path
				continue
			}
			asset := newAsset(inventory.AssetPrompt, scopedScope("deepseek-harness-instructions", dir), "deepseek-harness:instruction:"+filepath.ToSlash(path))
			asset.SourcePath = path
			asset.SourceHash = sha256Hex(data)
			asset.ContentHash = asset.SourceHash
			asset.Metadata = map[string]any{
				"kind":      "instruction",
				"source":    source,
				"candidate": true,
				// 静态扫描不证明该文件已进入模型请求。
				"loaded": false,
			}
			asset.ObservedAt = now
			assets = append(assets, asset)
		}
	}

	agentsHome := opts.AgentsHome
	if agentsHome == "" {
		agentsHome = filepath.Join(opts.Home, ".agents")
	}
	add(opts.HarnessHome, "user-dsh", instructionCandidates[:1])
	add(agentsHome, "user-agents", instructionCandidates[:1])

	workspaces := append([]string{}, opts.Workspaces...)
	sort.Strings(workspaces)
	for _, workspace := range workspaces {
		dir := filepath.Clean(workspace)
		for depth := 0; depth < maxAncestorDepth; depth++ {
			add(dir, "project", instructionCandidates)
			add(dir, "project-local", localInstructionCandidates)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return assets, complete, coverage
}
